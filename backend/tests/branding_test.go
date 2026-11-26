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

	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	status, _, _ := e.raw(http.MethodPut, "/v1/branding/images/logo", alice, "image/png", buf.Bytes())
	expect(t, status, http.StatusForbidden)
	status, body, _ := e.raw(http.MethodPut, "/v1/branding/images/logo", admin, "image/png", buf.Bytes())
	expect(t, status, http.StatusOK, string(body))
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	status, _, _ = e.raw(http.MethodPut, "/v1/branding/images/favicon", admin, "image/svg+xml", svg)
	expect(t, status, http.StatusOK)
	status, _, _ = e.raw(http.MethodPut, "/v1/branding/images/login_background", admin, "image/png", []byte("not an image"))
	expect(t, status, http.StatusUnprocessableEntity)
	status, _, _ = e.raw(http.MethodPut, "/v1/branding/images/logo", admin, "image/png", bytes.Repeat(buf.Bytes(), 600<<10/buf.Len()+1))
	expect(t, status, http.StatusUnprocessableEntity)

	// Told before sign-in, with versioned paths that are cached for good.
	meta := e.GET("/v1/meta", nil)
	expect(t, meta.get("branding", "primary"), any("#aa3300"))
	expect(t, meta.get("branding", "login_background"), any(""))
	logo := meta.get("branding", "logo").(string)
	expect(t, strings.HasPrefix(logo, "/v1/branding/images/logo?v="), true, logo)
	served := e.GET(logo, nil)
	expect(t, served.status, http.StatusOK)
	expect(t, served.header.Get("Content-Type"), "image/png")
	expect(t, served.header.Get("Cache-Control"), "public, max-age=31536000, immutable")
	// An SVG opened on its own runs nothing.
	icon := e.GET(meta.get("branding", "favicon").(string), nil)
	expect(t, strings.Contains(icon.header.Get("Content-Security-Policy"), "sandbox"), true)

	expect(t, e.DELETE("/v1/branding/images/logo", admin).status, http.StatusOK)
	expect(t, e.GET("/v1/meta", nil).get("branding", "logo"), any(""))
	// Off, the platform looks as it always did.
	e.turn("branding", false)
	expect(t, e.GET("/v1/meta", nil).get("branding"), nil)
	expect(t, e.GET("/v1/branding/images/favicon", nil).status, http.StatusNotFound)
}
