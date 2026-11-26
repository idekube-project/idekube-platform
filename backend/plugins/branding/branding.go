// Package branding is the plugin that dresses the platform as an
// installation's own: its colours, a logo, a favicon and the backdrop of the
// sign-in page. The UI reads all of it from what the plugin tells before
// sign-in; turned off, the platform looks as it always does.
package branding

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"net/http"
	"slices"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/platform"
	"github.com/idekube-project/idekube-platform/backend/core/plugin"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/modules"
	"github.com/idekube-project/idekube-platform/backend/plugins/branding/store"
)

const (
	Name = "branding"
	// Who may change it: those who change the platform's settings.
	manage = "settings:write"

	svgCSP = "default-src 'none'; style-src 'unsafe-inline'; sandbox"
)

//go:embed migrations/*.sql
var migrations embed.FS

type Settings struct {
	Primary     string `json:"primary" pattern:"^(#[0-9a-fA-F]{6})?$" doc:"The brand's colour in the light theme, e.g. #26707f; empty keeps the platform's." patternDescription:"a colour such as #26707f"`
	PrimaryDark string `json:"primary_dark" pattern:"^(#[0-9a-fA-F]{6})?$" doc:"In the dark theme; empty lightens the light theme's." patternDescription:"a colour such as #26707f"`
}

var Section = settings.New(Name, "Branding", func() Settings { return Settings{} })

// An image the platform shows, and the most it may weigh.
type image struct {
	name  string
	limit int
}

var images = []image{
	{"logo", 512 << 10},
	{"favicon", 256 << 10},
	{"login_background", 4 << 20},
	{"background", 4 << 20},
}

func imageOf(name string) (image, error) {
	i := slices.IndexFunc(images, func(im image) bool { return im.name == name })
	if i < 0 {
		return image{}, apierr.NotFound("not_found", "no image %s", name)
	}
	return images[i], nil
}

type Branding struct {
	d *module.Deps
}

func New(d *module.Deps, _ *modules.Platform) *module.Module {
	b := &Branding{d: d}
	return &module.Module{
		Name:    Name,
		Actions: []string{"branding.image_set", "branding.image_delete"},
		Plugin: &plugin.Info{
			Title:       "Branding",
			Description: "Dresses the platform in an installation's own colours, logo, favicon and sign-in backdrop.",
		},
		Migrations: module.Migrations(migrations),
		Public:     module.Tells(b.public),
		Routes:     b.routes,
		Settings:   []settings.Entry{Section},
	}
}

// Public is how the UI dresses itself; an image is the path (or CDN URL when
// configured) it is served at, with its version, or empty.
type Public struct {
	Primary         string `json:"primary"`
	PrimaryDark     string `json:"primary_dark"`
	Logo            string `json:"logo"`
	LogoType        string `json:"logo_type,omitempty" doc:"MIME type of the uploaded logo, e.g. image/svg+xml."`
	Favicon         string `json:"favicon"`
	FaviconType     string `json:"favicon_type,omitempty" doc:"MIME type of the uploaded favicon, e.g. image/svg+xml."`
	LoginBackground string `json:"login_background"`
	Background      string `json:"background" doc:"Behind every page once signed in, veiled in the theme's background."`
}

func shortDigest(digest string) string {
	return digest[:min(len(digest), 16)]
}

func imagePathOf(name, digest string) string {
	return fmt.Sprintf("/v1/branding/images/%s?v=%s", name, shortDigest(digest))
}

func versionMatches(version, digest string) bool {
	if version == "" || digest == "" {
		return false
	}
	return version == shortDigest(digest) || version == digest
}

func buildPublic(s Settings, settingsStore *settings.Store, versions []store.VersionsRow) Public {
	out := Public{Primary: s.Primary, PrimaryDark: s.PrimaryDark}
	for _, v := range versions {
		path := platform.AssetURL(settingsStore, imagePathOf(v.Name, v.Digest))
		switch v.Name {
		case "logo":
			out.Logo = path
			out.LogoType = v.ContentType
		case "favicon":
			out.Favicon = path
			out.FaviconType = v.ContentType
		case "login_background":
			out.LoginBackground = path
		case "background":
			out.Background = path
		}
	}
	return out
}

func (b *Branding) public(ctx context.Context, q db.DBTX) (Public, error) {
	s := Section.Of(b.d.Settings)
	versions, err := store.New(q).Versions(ctx)
	if err != nil {
		return Public{Primary: s.Primary, PrimaryDark: s.PrimaryDark}, err
	}
	return buildPublic(s, b.d.Settings, versions), nil
}

type imagePath struct {
	Name string `path:"name" enum:"logo,favicon,login_background,background"`
}

type imageGetIn struct {
	Name        string `path:"name" enum:"logo,favicon,login_background,background"`
	Version     string `query:"v" doc:"Content hash version from /v1/meta; matching values receive immutable caching."`
	IfNoneMatch string `header:"If-None-Match"`
}

type imageIn struct {
	Name        string `path:"name" enum:"logo,favicon,login_background,background"`
	ContentType string `header:"Content-Type"`
	RawBody     []byte `contentType:"image/png,image/jpeg,image/gif,image/webp,image/svg+xml,image/x-icon,image/vnd.microsoft.icon" maxLength:"4194304"`
}

func buildImageResponse(row store.BrandingImage, version, ifNoneMatch string) *platform.PublicAsset {
	out := platform.NewPublicAsset(
		row.ContentType,
		row.Data,
		row.Digest,
		versionMatches(version, row.Digest),
		ifNoneMatch,
	)
	// An SVG opened on its own is a page of the console's origin: it may
	// run nothing.
	out.Policy = svgCSP
	return &out
}

// kind reads what an image is from its bytes, not from what it is said to be.
func kind(raw []byte) (string, error) {
	switch detected := http.DetectContentType(raw); detected {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/x-icon":
		return detected, nil
	}
	if isSVG(raw) {
		return "image/svg+xml", nil
	}
	return "", apierr.Invalid("not a PNG, JPEG, GIF, WebP, SVG or ICO image")
}

func (b *Branding) routes(a *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "branding") }

	set := op(http.MethodPut, "/v1/branding/images/{name}", "set_branding_image")
	set.Description = "Upload the logo (512 KiB at most), the favicon (256 KiB) or the sign-in backdrop (4 MiB): a PNG, JPEG, GIF, WebP, SVG or ICO image."
	set.MaxBodyBytes = 4<<20 + 1
	api.Register(a, set, api.Require(manage),
		func(ctx context.Context, r *api.Request, in *imageIn) (*api.Body[Public], error) {
			im, err := imageOf(in.Name)
			if err != nil {
				return nil, err
			}
			if len(in.RawBody) > im.limit {
				return nil, apierr.Invalid("the %s may weigh %d KiB at most", im.name, im.limit>>10)
			}
			contentType, err := kind(in.RawBody)
			if err != nil {
				return nil, err
			}
			data := in.RawBody
			if contentType == "image/svg+xml" {
				data, err = sanitizeSVG(in.RawBody)
				if err != nil {
					return nil, apierr.Invalid("invalid SVG image: %s", err.Error())
				}
				if len(data) > im.limit {
					return nil, apierr.Invalid("the %s may weigh %d KiB at most", im.name, im.limit>>10)
				}
			}
			sum := sha256.Sum256(data)
			if err := store.New(r.Tx).SetImage(ctx, store.SetImageParams{
				Name: im.name, ContentType: contentType, Data: data, Digest: hex.EncodeToString(sum[:]),
			}); err != nil {
				return nil, err
			}
			if err := b.d.Audit.Record(ctx, r.Tx, r.Actor, "branding.image_set", im.name, audit.Detail{"bytes": len(data), "type": contentType}); err != nil {
				return nil, err
			}
			out, err := b.public(ctx, r.Tx)
			return api.Reply(out), err
		})

	api.Register(a, op(http.MethodDelete, "/v1/branding/images/{name}", "delete_branding_image"), api.Require(manage),
		func(ctx context.Context, r *api.Request, in *imagePath) (*api.Body[Public], error) {
			deleted, err := store.New(r.Tx).DeleteImage(ctx, in.Name)
			if err != nil {
				return nil, err
			}
			if deleted > 0 {
				if err := b.d.Audit.Record(ctx, r.Tx, r.Actor, "branding.image_delete", in.Name, nil); err != nil {
					return nil, err
				}
			}
			out, err := b.public(ctx, r.Tx)
			return api.Reply(out), err
		})

	get := op(http.MethodGet, "/v1/branding/images/{name}", "get_branding_image")
	get.Description = "An image of the branding. Public, since the sign-in page shows it; versioned requests (?v=<digest>) are cached immutably and support ETag/304 and cross-origin CDN delivery."
	api.Register(a, get, api.Public,
		func(ctx context.Context, r *api.Request, in *imageGetIn) (*platform.PublicAsset, error) {
			row, err := store.New(r.Tx).Image(ctx, in.Name)
			if db.IsNotFound(err) {
				return nil, apierr.NotFound("not_found", "no image %s", in.Name)
			}
			if err != nil {
				return nil, err
			}
			return buildImageResponse(row, in.Version, in.IfNoneMatch), nil
		})
}
