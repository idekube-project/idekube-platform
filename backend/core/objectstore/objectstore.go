// Package objectstore keeps large blobs in an S3-compatible object store: what
// plugins archive, back up or hand to workspaces. Its credentials never leave
// the control plane; a worker is given presigned URLs.
package objectstore

import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/outbound"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
)

const (
	// Maximum keys accepted by a single S3 DeleteObjects request.
	deleteBatchSize = 1000
	// Maximum cached per-endpoint S3 clients kept in memory at once.
	maxClients = 64
	// Consecutive transport or 5xx failures before the circuit opens.
	breakerThreshold = 3
	// How long the circuit stays open before allowing a single half-open probe.
	breakerCooldown = 30 * time.Second
	// Maximum time Check waits for the bucket probe.
	checkTimeout = 10 * time.Second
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

// ErrUnavailable is what operations answer while the object store circuit
// breaker is open.
func ErrUnavailable() *apierr.Error {
	e := apierr.New(http.StatusBadGateway, "object_storage_unreachable", "object storage is temporarily unreachable")
	e.RetryAfter = int(breakerCooldown / time.Second)
	return e
}

func newHTTPClient() *http.Client {
	return &http.Client{
		CheckRedirect: outbound.NoRedirect,
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          100,
			MaxIdleConnsPerHost:   32,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 30 * time.Second,
			ExpectContinueTimeout: time.Second,
		},
	}
}

func (s Settings) client(endpoint string, httpClient *http.Client) *s3.Client {
	return s3.New(s3.Options{
		BaseEndpoint: aws.String(endpoint),
		Region:       s.Region,
		UsePathStyle: s.PathStyle,
		Credentials:  credentials.NewStaticCredentialsProvider(s.AccessKey, string(s.SecretKey), ""),
		HTTPClient:   httpClient,
		// S3-compatible stores do not all take the checksums AWS adds.
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
	})
}

type breakerState uint8

const (
	breakerClosed breakerState = iota
	breakerOpen
	breakerHalfOpen
)

// circuitBreaker is an explicit 3-state circuit breaker (Closed -> Open -> HalfOpen).
type circuitBreaker struct {
	state     breakerState
	failures  int
	openUntil time.Time
	probeID   uint64
	nextProbe uint64
}

func (b *circuitBreaker) reset() {
	b.state = breakerClosed
	b.failures = 0
	b.openUntil = time.Time{}
	b.probeID = 0
}

func (b *circuitBreaker) available(now time.Time) bool {
	switch b.state {
	case breakerClosed:
		return true
	case breakerOpen:
		return !now.Before(b.openUntil)
	case breakerHalfOpen:
		return false
	default:
		return false
	}
}

func (b *circuitBreaker) acquire(now time.Time) (probeID uint64, ok bool) {
	switch b.state {
	case breakerClosed:
		return 0, true
	case breakerOpen:
		if now.Before(b.openUntil) {
			return 0, false
		}
		b.state = breakerHalfOpen
		b.nextProbe++
		b.probeID = b.nextProbe
		return b.probeID, true
	case breakerHalfOpen:
		return 0, false
	default:
		return 0, false
	}
}

func (b *circuitBreaker) onSuccess() {
	b.reset()
}

func (b *circuitBreaker) onFailure(now time.Time, threshold int, cooldown time.Duration, probeID uint64) (open bool) {
	switch b.state {
	case breakerHalfOpen:
		if probeID != 0 && probeID == b.probeID {
			b.state = breakerOpen
			b.probeID = 0
			b.failures++
			b.openUntil = now.Add(cooldown)
			return true
		}
		// Non-probe failure (e.g. Check) while a half-open probe is in flight:
		// do not corrupt HalfOpen into simultaneous Open + HalfOpen.
		b.failures++
		return false
	case breakerOpen:
		b.failures++
		b.openUntil = now.Add(cooldown)
		return true
	default:
		b.failures++
		if b.failures >= threshold {
			b.state = breakerOpen
			b.openUntil = now.Add(cooldown)
			return true
		}
		return false
	}
}

func (b *circuitBreaker) releaseProbe(probeID uint64) {
	if probeID != 0 && b.state == breakerHalfOpen && b.probeID == probeID {
		b.state = breakerOpen
		b.probeID = 0
	}
}

// breakerLease ensures a half-open probe slot is always released even if the
// S3 operation or caller callback panics.
type breakerLease struct {
	store   *Store
	s       Settings
	probeID uint64
	done    bool
}

func (l *breakerLease) succeed() {
	if l.done {
		return
	}
	l.done = true
	l.store.recordSuccess(l.s)
}

func (l *breakerLease) finish(ctx context.Context, err error) error {
	if l.done {
		return err
	}
	l.done = true
	return l.store.finish(ctx, l.s, l.probeID, err)
}

func (l *breakerLease) release() {
	if l.done {
		return
	}
	l.done = true
	if l.probeID != 0 {
		l.store.releaseProbe(l.s, l.probeID)
	}
}

// Store reaches the object store its settings name.
type Store struct {
	read      func() Settings
	http      *http.Client
	threshold int
	cooldown  time.Duration
	now       func() time.Time

	mu          sync.Mutex
	cached      Settings
	clients     map[string]*s3.Client
	clientOrder []string
	breaker     circuitBreaker
}

func New(store *settings.Store) *Store {
	return &Store{
		read:      func() Settings { return Section.Of(store) },
		http:      newHTTPClient(),
		threshold: breakerThreshold,
		cooldown:  breakerCooldown,
		now:       time.Now,
	}
}

// syncLocked resets cached clients and circuit breaker state whenever settings change.
func (o *Store) syncLocked(s Settings) {
	if s == o.cached && o.clients != nil {
		return
	}
	o.cached = s
	o.clients = map[string]*s3.Client{}
	o.clientOrder = nil
	o.breaker.reset()
}

func (o *Store) touchOrderLocked(endpoint string) {
	if idx := slices.Index(o.clientOrder, endpoint); idx >= 0 {
		o.clientOrder = append(o.clientOrder[:idx], o.clientOrder[idx+1:]...)
	}
	o.clientOrder = append(o.clientOrder, endpoint)
}

func (o *Store) clientLocked(s Settings, endpoint string) *s3.Client {
	if c, ok := o.clients[endpoint]; ok {
		if endpoint != s.Endpoint {
			o.touchOrderLocked(endpoint)
		}
		return c
	}
	if endpoint != s.Endpoint {
		for len(o.clients) >= maxClients && len(o.clientOrder) > 0 {
			victim := o.clientOrder[0]
			o.clientOrder[0] = ""
			o.clientOrder = o.clientOrder[1:]
			delete(o.clients, victim)
		}
		o.clientOrder = append(o.clientOrder, endpoint)
	}
	c := s.client(endpoint, o.http)
	o.clients[endpoint] = c
	return c
}

// EvictEndpoint drops a cached per-worker override endpoint client, e.g. when
// a worker's object storage endpoint changes or the worker is removed.
func (o *Store) EvictEndpoint(endpoint string) {
	if endpoint == "" {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if endpoint == o.cached.Endpoint {
		return
	}
	delete(o.clients, endpoint)
	if idx := slices.Index(o.clientOrder, endpoint); idx >= 0 {
		o.clientOrder = append(o.clientOrder[:idx], o.clientOrder[idx+1:]...)
	}
}

func (o *Store) clientFor(endpoint string) (Settings, *s3.Client, error) {
	s := o.read()
	if s.Endpoint == "" {
		o.mu.Lock()
		o.syncLocked(s)
		o.mu.Unlock()
		return s, nil, Unset()
	}
	target := cmp.Or(endpoint, s.Endpoint)
	o.mu.Lock()
	defer o.mu.Unlock()
	o.syncLocked(s)
	return s, o.clientLocked(s, target), nil
}

func (o *Store) errUnavailable() *apierr.Error {
	e := apierr.New(http.StatusBadGateway, "object_storage_unreachable", "object storage is temporarily unreachable")
	e.RetryAfter = max(1, int(o.cooldown/time.Second))
	return e
}

// begin returns the active settings, cached client, and a lease that releases
// any half-open probe slot on panic. Calls fail fast while the breaker is open.
func (o *Store) begin() (s Settings, c *s3.Client, lease *breakerLease, err error) {
	s = o.read()
	if s.Endpoint == "" {
		o.mu.Lock()
		o.syncLocked(s)
		o.mu.Unlock()
		return s, nil, nil, Unset()
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.syncLocked(s)
	probeID, ok := o.breaker.acquire(o.now())
	if !ok {
		return s, nil, nil, o.errUnavailable()
	}
	return s, o.clientLocked(s, s.Endpoint), &breakerLease{store: o, s: s, probeID: probeID}, nil
}

func (o *Store) recordSuccess(s Settings) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.cached != s {
		return
	}
	o.breaker.onSuccess()
}

func (o *Store) recordFailure(s Settings, probeID uint64) (open bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.cached != s {
		return false
	}
	return o.breaker.onFailure(o.now(), o.threshold, o.cooldown, probeID)
}

func (o *Store) releaseProbe(s Settings, probeID uint64) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.cached != s {
		return
	}
	o.breaker.releaseProbe(probeID)
}

func (o *Store) finish(ctx context.Context, s Settings, probeID uint64, err error) error {
	if err == nil {
		o.recordSuccess(s)
		return nil
	}
	if errors.Is(err, context.Canceled) && errors.Is(ctx.Err(), context.Canceled) {
		if probeID != 0 {
			o.releaseProbe(s, probeID)
		}
		return err
	}
	if isUnreachable(err) {
		logging.For("objectstore").WarnContext(ctx, "object storage unreachable", "bucket", s.Bucket, "error", err)
		open := o.recordFailure(s, probeID)
		apiErr := apierr.New(http.StatusBadGateway, "object_storage_unreachable", "object storage is temporarily unreachable")
		if open {
			apiErr.RetryAfter = max(1, int(o.cooldown/time.Second))
		}
		return apiErr
	}
	// A 4xx response proves the object store is reachable; a local reader error does not.
	if _, ok := errors.AsType[httpStatusError](err); ok {
		o.recordSuccess(s)
	} else if probeID != 0 {
		o.releaseProbe(s, probeID)
	}
	return err
}

// Configured tells whether an object store is set.
func (o *Store) Configured() bool { return o.read().Endpoint != "" }

// Available tells whether the object store is configured and its circuit
// breaker is not currently open.
func (o *Store) Available() bool {
	s := o.read()
	o.mu.Lock()
	defer o.mu.Unlock()
	o.syncLocked(s)
	if s.Endpoint == "" {
		return false
	}
	return o.breaker.available(o.now())
}

// Put stores what body holds under name, uploading it in parts as it is read.
func (o *Store) Put(ctx context.Context, name string, body io.Reader) error {
	s, c, lease, err := o.begin()
	if err != nil {
		return err
	}
	defer lease.release()
	_, err = transfermanager.New(c).UploadObject(ctx, &transfermanager.UploadObjectInput{
		Bucket: aws.String(s.Bucket), Key: aws.String(s.Prefix + name), Body: body,
	})
	return lease.finish(ctx, err)
}

// Open reads what is stored under name.
func (o *Store) Open(ctx context.Context, name string) (io.ReadCloser, error) {
	s, c, lease, err := o.begin()
	if err != nil {
		return nil, err
	}
	defer lease.release()
	out, err := c.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(s.Bucket), Key: aws.String(s.Prefix + name)})
	if err := lease.finish(ctx, err); err != nil {
		return nil, err
	}
	return out.Body, nil
}

// Delete removes what is stored under name; it is no error that nothing is.
func (o *Store) Delete(ctx context.Context, name string) error {
	s, c, lease, err := o.begin()
	if err != nil {
		return err
	}
	defer lease.release()
	_, err = c.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(s.Bucket), Key: aws.String(s.Prefix + name)})
	return lease.finish(ctx, err)
}

// Presign is a URL that reads what is stored under name for ttl. endpoint,
// when set, is where the reader reaches the store, e.g. from a worker's
// cluster; the signature covers the host.
func (o *Store) Presign(ctx context.Context, name string, ttl time.Duration, endpoint string) (string, error) {
	s, c, err := o.clientFor(endpoint)
	if err != nil {
		return "", err
	}
	signed, err := s3.NewPresignClient(c).PresignGetObject(ctx,
		&s3.GetObjectInput{Bucket: aws.String(s.Bucket), Key: aws.String(s.Prefix + name)}, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", err
	}
	return signed.URL, nil
}

// PresignPut is a URL that writes what is stored under name for ttl, as
// Presign reads it.
func (o *Store) PresignPut(ctx context.Context, name string, ttl time.Duration, endpoint string) (string, error) {
	s, c, err := o.clientFor(endpoint)
	if err != nil {
		return "", err
	}
	signed, err := s3.NewPresignClient(c).PresignPutObject(ctx,
		&s3.PutObjectInput{Bucket: aws.String(s.Bucket), Key: aws.String(s.Prefix + name)}, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", err
	}
	return signed.URL, nil
}

// Object describes one object stored in the object store.
type Object struct {
	// Name is the logical key with the configured store Prefix stripped,
	// matching what Put, Open, and Delete accept.
	Name         string
	Size         int64
	LastModified time.Time
}

// WalkPrefix streams every object whose logical name starts with prefix to fn.
// Returning a non-nil error from fn stops traversal and returns that error
// without tripping the circuit breaker.
func (o *Store) WalkPrefix(ctx context.Context, prefix string, fn func(Object) error) error {
	s, c, lease, err := o.begin()
	if err != nil {
		return err
	}
	defer lease.release()
	pages := s3.NewListObjectsV2Paginator(c, &s3.ListObjectsV2Input{Bucket: aws.String(s.Bucket), Prefix: aws.String(s.Prefix + prefix)})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return lease.finish(ctx, err)
		}
		for _, object := range page.Contents {
			item := Object{
				Name:         strings.TrimPrefix(aws.ToString(object.Key), s.Prefix),
				Size:         aws.ToInt64(object.Size),
				LastModified: aws.ToTime(object.LastModified),
			}
			if err := fn(item); err != nil {
				lease.succeed()
				return err
			}
		}
	}
	lease.succeed()
	return nil
}

// ListPrefix returns all objects whose logical names start with prefix.
func (o *Store) ListPrefix(ctx context.Context, prefix string) ([]Object, error) {
	var out []Object
	err := o.WalkPrefix(ctx, prefix, func(obj Object) error {
		out = append(out, obj)
		return nil
	})
	return out, err
}

// DeletePrefix removes all objects whose logical names start with prefix;
// it is no error that nothing matches.
func (o *Store) DeletePrefix(ctx context.Context, prefix string) error {
	return o.DeleteAll(ctx, prefix)
}

// Size is how much is stored under names that start with prefix.
func (o *Store) Size(ctx context.Context, prefix string) (int64, error) {
	s, c, lease, err := o.begin()
	if err != nil {
		return 0, err
	}
	defer lease.release()
	var total int64
	pages := s3.NewListObjectsV2Paginator(c, &s3.ListObjectsV2Input{Bucket: aws.String(s.Bucket), Prefix: aws.String(s.Prefix + prefix)})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return 0, lease.finish(ctx, err)
		}
		for _, object := range page.Contents {
			total += aws.ToInt64(object.Size)
		}
	}
	lease.succeed()
	return total, nil
}

// DeleteAll removes what is stored under names that start with prefix; it
// is no error that nothing is.
func (o *Store) DeleteAll(ctx context.Context, prefix string) error {
	s, c, lease, err := o.begin()
	if err != nil {
		return err
	}
	defer lease.release()
	pages := s3.NewListObjectsV2Paginator(c, &s3.ListObjectsV2Input{Bucket: aws.String(s.Bucket), Prefix: aws.String(s.Prefix + prefix)})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return lease.finish(ctx, err)
		}
		for chunk := range slices.Chunk(page.Contents, deleteBatchSize) {
			objects := make([]types.ObjectIdentifier, len(chunk))
			for i, object := range chunk {
				objects[i] = types.ObjectIdentifier{Key: object.Key}
			}
			out, err := c.DeleteObjects(ctx, &s3.DeleteObjectsInput{
				Bucket: aws.String(s.Bucket),
				Delete: &types.Delete{Objects: objects, Quiet: aws.Bool(true)},
			})
			if err != nil {
				return lease.finish(ctx, err)
			}
			if err := deleteErrors(out.Errors); err != nil {
				return lease.finish(ctx, err)
			}
		}
	}
	return lease.finish(ctx, nil)
}

// Check tells whether the bucket can be reached with the credentials. It
// bypasses an open circuit so administrators can verify recovery immediately.
func (o *Store) Check(ctx context.Context) error {
	s, c, err := o.clientFor("")
	if err != nil {
		return err
	}
	checkCtx, cancel := withBoundedTimeout(ctx, checkTimeout)
	defer cancel()
	if _, err := c.HeadBucket(checkCtx, &s3.HeadBucketInput{Bucket: aws.String(s.Bucket)}); err != nil {
		if errors.Is(err, context.Canceled) && errors.Is(ctx.Err(), context.Canceled) {
			return err
		}
		logging.For("objectstore").WarnContext(ctx, "object storage check failed", "bucket", s.Bucket, "error", err)
		open := o.recordFailure(s, 0)
		apiErr := apierr.New(http.StatusBadGateway, "object_storage_unreachable", "object storage is temporarily unreachable")
		if open {
			apiErr.RetryAfter = max(1, int(o.cooldown/time.Second))
		}
		return apiErr
	}
	o.recordSuccess(s)
	return nil
}

func withBoundedTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= d {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, d)
}

type httpStatusError interface {
	error
	HTTPStatusCode() int
}

type serverDeleteError struct{ err error }

func (e serverDeleteError) Error() string { return e.err.Error() }
func (e serverDeleteError) Unwrap() error { return e.err }

func deleteErrors(errs []types.Error) error {
	if len(errs) == 0 {
		return nil
	}
	first := errs[0]
	err := fmt.Errorf("delete %s: %s: %s", aws.ToString(first.Key), aws.ToString(first.Code), aws.ToString(first.Message))
	if len(errs) > 1 {
		err = fmt.Errorf("%w (%d failed)", err, len(errs))
	}
	for _, e := range errs {
		switch aws.ToString(e.Code) {
		case "InternalError", "ServiceUnavailable", "SlowDown":
			return serverDeleteError{err}
		}
	}
	return err
}

func isUnreachable(err error) bool {
	if _, ok := errors.AsType[serverDeleteError](err); ok {
		return true
	}
	if resp, ok := errors.AsType[httpStatusError](err); ok {
		return resp.HTTPStatusCode() >= http.StatusInternalServerError
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	if _, ok := errors.AsType[*net.OpError](err); ok {
		return true
	}
	if _, ok := errors.AsType[*net.DNSError](err); ok {
		return true
	}
	if netErr, ok := errors.AsType[net.Error](err); ok && netErr.Timeout() {
		return true
	}
	if _, ok := errors.AsType[tls.RecordHeaderError](err); ok {
		return true
	}
	if _, ok := errors.AsType[x509.UnknownAuthorityError](err); ok {
		return true
	}
	if _, ok := errors.AsType[x509.HostnameError](err); ok {
		return true
	}
	if _, ok := errors.AsType[x509.CertificateInvalidError](err); ok {
		return true
	}
	return false
}
