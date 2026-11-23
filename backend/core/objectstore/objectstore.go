// Package objectstore keeps large blobs in an S3-compatible object store: what
// plugins archive, back up or hand to workspaces. Its credentials never leave
// the control plane; a worker is given presigned URLs.
package objectstore

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
)

type Settings struct {
	// Empty turns the object store off.
	Endpoint string `json:"endpoint" doc:"e.g. https://s3.eu-west-1.amazonaws.com or http://seaweedfs.storage:8333; empty turns the object store off."`
	Region   string `json:"region" advanced:"true"`
	Bucket   string `json:"bucket" doc:"It must exist. Abort incomplete multipart uploads after a day in its lifecycle rules."`
	// Every key starts with it.
	Prefix    string          `json:"prefix" advanced:"true" doc:"Every key starts with it, e.g. idekube/."`
	AccessKey string          `json:"access_key"`
	SecretKey settings.Secret `json:"secret_key"`
	// MinIO, SeaweedFS and Ceph usually want it.
	PathStyle bool `json:"path_style" advanced:"true" doc:"Name the bucket in the path rather than the host, as MinIO, SeaweedFS and Ceph usually want."`
}

func (s Settings) Validate() error {
	if s.Endpoint == "" {
		return nil
	}
	if u, err := url.Parse(s.Endpoint); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return errors.New("endpoint: not an http(s) URL")
	}
	if s.Bucket == "" {
		return errors.New("bucket: an object store needs one")
	}
	return nil
}

var Section = settings.New("object_storage", "Object storage", func() Settings {
	return Settings{Region: "us-east-1"}
})

// Unset is what features that need the object store answer without one.
func Unset() error {
	return apierr.Conflict("object_storage_unset", "no object storage is configured")
}

func (s Settings) client(endpoint string) *s3.Client {
	return s3.New(s3.Options{
		BaseEndpoint: aws.String(endpoint), Region: s.Region, UsePathStyle: s.PathStyle,
		Credentials: credentials.NewStaticCredentialsProvider(s.AccessKey, string(s.SecretKey), ""),
		// S3-compatible stores do not all take the checksums AWS adds.
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
	})
}

// Store reaches the object store its settings name.
type Store struct {
	settings *settings.Store
}

func New(settings *settings.Store) *Store {
	return &Store{settings: settings}
}

func (o *Store) current() (Settings, *s3.Client, error) {
	s := Section.Of(o.settings)
	if s.Endpoint == "" {
		return s, nil, Unset()
	}
	return s, s.client(s.Endpoint), nil
}

// Configured tells whether an object store is set.
func (o *Store) Configured() bool { return Section.Of(o.settings).Endpoint != "" }

// Put stores what body holds under name, uploading it in parts as it is read.
func (o *Store) Put(ctx context.Context, name string, body io.Reader) error {
	s, c, err := o.current()
	if err != nil {
		return err
	}
	_, err = transfermanager.New(c).UploadObject(ctx, &transfermanager.UploadObjectInput{
		Bucket: aws.String(s.Bucket), Key: aws.String(s.Prefix + name), Body: body,
	})
	return err
}

// Open reads what is stored under name.
func (o *Store) Open(ctx context.Context, name string) (io.ReadCloser, error) {
	s, c, err := o.current()
	if err != nil {
		return nil, err
	}
	out, err := c.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(s.Bucket), Key: aws.String(s.Prefix + name)})
	if err != nil {
		return nil, err
	}
	return out.Body, nil
}

// Delete removes what is stored under name; it is no error that nothing is.
func (o *Store) Delete(ctx context.Context, name string) error {
	s, c, err := o.current()
	if err != nil {
		return err
	}
	_, err = c.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(s.Bucket), Key: aws.String(s.Prefix + name)})
	return err
}

// Presign is a URL that reads what is stored under name for ttl. endpoint,
// when set, is where the reader reaches the store, e.g. from a worker's
// cluster; the signature covers the host.
func (o *Store) Presign(ctx context.Context, name string, ttl time.Duration, endpoint string) (string, error) {
	s, _, err := o.current()
	if err != nil {
		return "", err
	}
	signed, err := s3.NewPresignClient(s.client(cmp.Or(endpoint, s.Endpoint))).PresignGetObject(ctx,
		&s3.GetObjectInput{Bucket: aws.String(s.Bucket), Key: aws.String(s.Prefix + name)}, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", err
	}
	return signed.URL, nil
}

// PresignPut is a URL that writes what is stored under name for ttl, as
// Presign reads it.
func (o *Store) PresignPut(ctx context.Context, name string, ttl time.Duration, endpoint string) (string, error) {
	s, _, err := o.current()
	if err != nil {
		return "", err
	}
	signed, err := s3.NewPresignClient(s.client(cmp.Or(endpoint, s.Endpoint))).PresignPutObject(ctx,
		&s3.PutObjectInput{Bucket: aws.String(s.Bucket), Key: aws.String(s.Prefix + name)}, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", err
	}
	return signed.URL, nil
}

// Size is how much is stored under names that start with prefix.
func (o *Store) Size(ctx context.Context, prefix string) (int64, error) {
	s, c, err := o.current()
	if err != nil {
		return 0, err
	}
	var total int64
	pages := s3.NewListObjectsV2Paginator(c, &s3.ListObjectsV2Input{Bucket: aws.String(s.Bucket), Prefix: aws.String(s.Prefix + prefix)})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return 0, err
		}
		for _, object := range page.Contents {
			total += aws.ToInt64(object.Size)
		}
	}
	return total, nil
}

// DeleteAll removes what is stored under names that start with prefix; it
// is no error that nothing is.
func (o *Store) DeleteAll(ctx context.Context, prefix string) error {
	s, c, err := o.current()
	if err != nil {
		return err
	}
	pages := s3.NewListObjectsV2Paginator(c, &s3.ListObjectsV2Input{Bucket: aws.String(s.Bucket), Prefix: aws.String(s.Prefix + prefix)})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return err
		}
		for _, object := range page.Contents {
			if _, err := c.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(s.Bucket), Key: object.Key}); err != nil {
				return err
			}
		}
	}
	return nil
}

// Check tells whether the bucket can be reached with the credentials.
func (o *Store) Check(ctx context.Context) error {
	s, c, err := o.current()
	if err != nil {
		return err
	}
	if _, err := c.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(s.Bucket)}); err != nil {
		return apierr.New(http.StatusBadGateway, "object_storage_unreachable", "%s", fmt.Sprintf("bucket %s: %v", s.Bucket, err))
	}
	return nil
}
