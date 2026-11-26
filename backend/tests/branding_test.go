package tests

import (
	"bytes"
	"image"
	"image/png"
	"net/http"
	"strings"
	"testing"
)

func TestPlugins_BrandingDressesPlatform(t *testing.T) {
	extended(t)
	e := setup(t)
	admin, alice := e.admin(), e.alice()
	expect(t, e.turn("branding", true).status, http.StatusOK)
	set := e.PATCH("/v1/settings/branding", admin, map[string]any{"primary": "#aa3300"})
	expect(t, set.status, http.StatusOK, set.body)
	expect(t, e.PATCH("/v1/settings/branding", admin, map[string]any{"primary": "red"}).status, http.StatusUnprocessableEntity)
	expect(t, e.PATCH("/v1/settings/platform", admin, map[string]any{"cdn_url": "ftp://cdn.example.com"}).status, http.StatusUnprocessableEntity)
	expect(t, e.PATCH("/v1/settings/platform", admin, map[string]any{"cdn_url": "https://cdn.example.com?bad=1"}).status, http.StatusUnprocessableEntity)

	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	status, _, _ := e.raw(http.MethodPut, "/v1/branding/images/logo", alice, "image/png", buf.Bytes())
	expect(t, status, http.StatusForbidden)
	status, body, _ := e.raw(http.MethodPut, "/v1/branding/images/logo", admin, "image/png", buf.Bytes())
	expect(t, status, http.StatusOK, string(body))

	// Both logo and favicon accept SVG and sanitize scripts, events, foreignObject and unsafe URIs.
	dirtySVG := []byte(`<?xml version="1.0" encoding="UTF-8"?><!-- comment --><svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"><script>alert(1)</script><foreignObject><body>x</body></foreignObject><a href="javascript:alert(2)"><circle cx="8" cy="8" r="6" fill="#26707f"/></a></svg>`)
	status, _, _ = e.raw(http.MethodPut, "/v1/branding/images/favicon", admin, "image/svg+xml", dirtySVG)
	expect(t, status, http.StatusOK)
	status, _, _ = e.raw(http.MethodPut, "/v1/branding/images/login_background", admin, "image/png", []byte("not an image"))
	expect(t, status, http.StatusUnprocessableEntity)
	status, _, _ = e.raw(http.MethodPut, "/v1/branding/images/logo", admin, "image/png", bytes.Repeat(buf.Bytes(), 600<<10/buf.Len()+1))
	expect(t, status, http.StatusUnprocessableEntity)

	// Told before sign-in, with versioned paths that are cached for good.
	meta := e.GET("/v1/meta", nil)
	expect(t, meta.get("branding", "primary"), any("#aa3300"))
	expect(t, meta.get("branding", "login_background"), any(""))
	expect(t, meta.get("branding", "favicon_type"), any("image/svg+xml"))
	logo := meta.get("branding", "logo").(string)
	expect(t, strings.HasPrefix(logo, "/v1/branding/images/logo?v="), true, logo)
	served := e.GET(logo, nil)
	expect(t, served.status, http.StatusOK)
	expect(t, served.header.Get("Content-Type"), "image/png")
	expect(t, served.header.Get("Cache-Control"), "public, max-age=31536000, immutable")
	expect(t, served.header.Get("Access-Control-Allow-Origin"), "*")
	expect(t, served.header.Get("Cross-Origin-Resource-Policy"), "cross-origin")
	expect(t, served.header.Get("Vary"), "Origin")
	etag := served.header.Get("ETag")
	expect(t, strings.HasPrefix(etag, `"`), true, etag)

	// Unversioned or stale requests revalidate instead of being cached forever; matching ETag returns 304.
	unversioned := e.GET("/v1/branding/images/logo", nil)
	expect(t, unversioned.status, http.StatusOK)
	expect(t, unversioned.header.Get("Cache-Control"), "public, max-age=60, must-revalidate")
	stale := e.GET("/v1/branding/images/logo?v=stale00000000000", nil)
	expect(t, stale.status, http.StatusOK)
	expect(t, stale.header.Get("Cache-Control"), "public, max-age=60, must-revalidate")
	notModified := e.GET(logo, headers{"If-None-Match": etag})
	expect(t, notModified.status, http.StatusNotModified)
	expect(t, notModified.header.Get("ETag"), etag)

	// An SVG opened on its own runs nothing and is sanitized before storage.
	status, iconBody, iconHdr := e.raw(http.MethodGet, meta.get("branding", "favicon").(string), nil, "", nil)
	expect(t, status, http.StatusOK)
	expect(t, iconHdr.Get("Content-Type"), "image/svg+xml")
	expect(t, strings.Contains(iconHdr.Get("Content-Security-Policy"), "sandbox"), true)
	expect(t, iconHdr.Get("X-Content-Type-Options"), "nosniff")
	expect(t, strings.Contains(string(iconBody), "<script"), false, string(iconBody))
	expect(t, strings.Contains(string(iconBody), "onload"), false, string(iconBody))
	expect(t, strings.Contains(string(iconBody), "foreignObject"), false, string(iconBody))
	expect(t, strings.Contains(string(iconBody), "javascript:"), false, string(iconBody))
	expect(t, strings.Contains(string(iconBody), `<circle cx="8" cy="8" r="6" fill="#26707f"`), true, string(iconBody))

	// Logo also accepts sanitized SVG vector uploads.
	status, _, _ = e.raw(http.MethodPut, "/v1/branding/images/logo", admin, "image/svg+xml", dirtySVG)
	expect(t, status, http.StatusOK)
	svgLogoURL := e.GET("/v1/meta", nil).get("branding", "logo").(string)
	status, logoBody, logoHdr := e.raw(http.MethodGet, svgLogoURL, nil, "", nil)
	expect(t, status, http.StatusOK)
	expect(t, logoHdr.Get("Content-Type"), "image/svg+xml")
	expect(t, strings.Contains(string(logoBody), "<script"), false, string(logoBody))

	// Platform CDN URL prefixes versioned image URLs in /v1/meta without trailing slashes.
	cdnSet := e.PATCH("/v1/settings/platform", admin, map[string]any{"cdn_url": "https://cdn.example.com/"})
	expect(t, cdnSet.status, http.StatusOK, cdnSet.body)
	expect(t, cdnSet.get("value", "cdn_url"), any("https://cdn.example.com"))
	cdnMeta := e.GET("/v1/meta", nil)
	expect(t, strings.HasPrefix(cdnMeta.get("branding", "logo").(string), "https://cdn.example.com/v1/branding/images/logo?v="), true)
	expect(t, strings.HasPrefix(cdnMeta.get("branding", "favicon").(string), "https://cdn.example.com/v1/branding/images/favicon?v="), true)
	expect(t, e.PATCH("/v1/settings/platform", admin, map[string]any{"cdn_url": ""}).status, http.StatusOK)

	expect(t, e.DELETE("/v1/branding/images/logo", admin).status, http.StatusOK)
	expect(t, e.GET("/v1/meta", nil).get("branding", "logo"), any(""))
	// Off, the platform looks as it always did.
	e.turn("branding", false)
	expect(t, e.GET("/v1/meta", nil).get("branding"), nil)
	expect(t, e.GET("/v1/branding/images/favicon", nil).status, http.StatusNotFound)
}
