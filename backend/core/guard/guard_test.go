package guard

import (
	"net/http/httptest"
	"testing"
)

func TestTheClientIsTheFirstAddressNotOfATrustedProxy(t *testing.T) {
	cfg := Section.Get()
	t.Cleanup(func() { Section.Set(cfg) })
	for name, c := range map[string]struct {
		peer, forwarded, header, headerValue, want string
	}{
		"direct":                {peer: "203.0.113.7:4000", want: "203.0.113.7"},
		"a direct client lies":  {peer: "203.0.113.7:4000", forwarded: "1.1.1.1", want: "203.0.113.7"},
		"through the ingress":   {peer: "10.0.0.5:4000", forwarded: "203.0.113.7", want: "203.0.113.7"},
		"spoofed on the left":   {peer: "10.0.0.5:4000", forwarded: "1.1.1.1, 203.0.113.7", want: "203.0.113.7"},
		"two proxies":           {peer: "10.0.0.5:4000", forwarded: "203.0.113.7, 192.168.1.2", want: "203.0.113.7"},
		"only proxies":          {peer: "10.0.0.5:4000", forwarded: "192.168.1.2", want: "192.168.1.2"},
		"the outermost proxy":   {peer: "10.0.0.5:4000", forwarded: "198.51.100.1", header: "CF-Connecting-IP", headerValue: "203.0.113.7", want: "203.0.113.7"},
		"a header not believed": {peer: "203.0.113.9:4000", header: "CF-Connecting-IP", headerValue: "1.1.1.1", want: "203.0.113.9"},
	} {
		t.Run(name, func(t *testing.T) {
			settings := cfg
			settings.ClientIPHeader = c.header
			Section.Set(settings)
			r := httptest.NewRequestWithContext(t.Context(), "GET", "/v1/meta", nil)
			r.RemoteAddr = c.peer
			if c.forwarded != "" {
				r.Header.Set("X-Forwarded-For", c.forwarded)
			}
			if c.header != "" {
				r.Header.Set(c.header, c.headerValue)
			}
			if got := ClientIP(r); got != c.want {
				t.Errorf("got %s, want %s", got, c.want)
			}
		})
	}
}

func TestSettingsCatchWhatTheSchemaCannot(t *testing.T) {
	s := Section.Get()
	s.TrustedProxies = []string{"10.0.0.0"}
	if s.Validate() == nil {
		t.Error("an address is not a network")
	}
	s = Section.Get()
	s.Turnstile.Mode = "failures"
	if s.Validate() == nil {
		t.Error("a challenge needs its keys")
	}
}
