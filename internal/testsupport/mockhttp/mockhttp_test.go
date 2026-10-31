package mockhttp_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/idekube-project/idekube-platform/internal/testsupport/mockhttp"
)

func TestPKCE(t *testing.T) {
	// The example of RFC 7636 Appendix B.
	const verifier, challenge = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk", "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	if got := mockhttp.PKCEChallenge(verifier); got != challenge {
		t.Fatalf("PKCEChallenge = %s, want %s", got, challenge)
	}
	fresh := mockhttp.NewPKCEVerifier()
	for _, tc := range []struct {
		name                        string
		method, challenge, verifier string
		ok                          bool
	}{
		{"S256", mockhttp.PKCEMethodS256, challenge, verifier, true},
		{"fresh S256", mockhttp.PKCEMethodS256, mockhttp.PKCEChallenge(fresh), fresh, true},
		{"plain", mockhttp.PKCEMethodPlain, fresh, fresh, true},
		{"S256 mismatch", mockhttp.PKCEMethodS256, challenge, fresh, false},
		{"plain mismatch", mockhttp.PKCEMethodPlain, verifier, fresh, false},
		{"short verifier", mockhttp.PKCEMethodPlain, verifier[:42], verifier[:42], false},
		{"reserved character", mockhttp.PKCEMethodPlain, verifier + "/", verifier + "/", false},
		{"unknown method", "S512", challenge, verifier, false},
	} {
		if err := mockhttp.VerifyPKCE(tc.method, tc.challenge, tc.verifier); (err == nil) != tc.ok {
			t.Errorf("%s: VerifyPKCE error = %v, want ok %v", tc.name, err, tc.ok)
		}
	}
}

func TestFaults(t *testing.T) {
	faults := mockhttp.NewFaults()
	handler := faults.Wrap("ep", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	serve := func() *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		handler(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
		return recorder
	}
	faults.Inject("ep", mockhttp.Fault{Status: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {"1"}}, Body: "slow down", Times: 2})
	for i := range 2 {
		if r := serve(); r.Code != http.StatusTooManyRequests || r.Header().Get("Retry-After") != "1" || r.Body.String() != "slow down" {
			t.Errorf("request %d: %d %v %q, want the injected response", i, r.Code, r.Header(), r.Body.String())
		}
	}
	if r := serve(); r.Code != http.StatusNoContent {
		t.Errorf("after the fault ran out: %d, want 204", r.Code)
	}
	faults.Inject("ep", mockhttp.Fault{Status: http.StatusBadGateway})
	for range 3 {
		if r := serve(); r.Code != http.StatusBadGateway {
			t.Errorf("unlimited fault: %d, want 502", r.Code)
		}
	}
	faults.Clear()
	if r := serve(); r.Code != http.StatusNoContent {
		t.Errorf("after Clear: %d, want 204", r.Code)
	}
	if n := faults.Requests("ep"); n != 7 {
		t.Errorf("Requests = %d, want 7", n)
	}
}
