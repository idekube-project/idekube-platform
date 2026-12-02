package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseSidecarConfigRevision(t *testing.T) {
	t.Parallel()

	good := []struct {
		name string
		body string
		want int64
	}{
		{name: "protojson_string", body: `{"revision":"10400","env":{"A":"1"}}`, want: 10400},
		{name: "json_number", body: `{"revision":7}`, want: 7},
		{name: "padded_string", body: `{"revision":" 42 "}`, want: 42},
	}
	for _, tc := range good {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := parseSidecarConfigRevision([]byte(tc.body))
			if err != nil {
				t.Fatalf("parseSidecarConfigRevision(%s) unexpected error: %v", tc.body, err)
			}
			if got != tc.want {
				t.Fatalf("parseSidecarConfigRevision(%s) = %d, want %d", tc.body, got, tc.want)
			}
		})
	}

	bad := []struct {
		name string
		body string
	}{
		{name: "empty_json", body: `{}`},
		{name: "null_revision", body: `{"revision":null}`},
		{name: "zero_number", body: `{"revision":0}`},
		{name: "negative_string", body: `{"revision":"-3"}`},
		{name: "non_numeric_string", body: `{"revision":"abc"}`},
		{name: "malformed_json", body: `{not-json`},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got, err := parseSidecarConfigRevision([]byte(tc.body)); err == nil {
				t.Fatalf("parseSidecarConfigRevision(%s) = %d, want error", tc.body, got)
			}
		})
	}
}

func TestSidecarMuxPutConfigMonotonicAndRejectsBadInput(t *testing.T) {
	t.Parallel()
	r := &responder{}
	mux := r.sidecarMux()

	do := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://ws-abc.idekube.internal"+path, strings.NewReader(body))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	if rec := do(http.MethodPut, "/agent/v1/config", `{"revision":"bad"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed revision status = %d, want 400", rec.Code)
	}
	if rec := do(http.MethodPut, "/agent/v1/config", `{"revision":"10400"}`); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"revision":10400`) {
		t.Fatalf("protojson PUT = (%d, %q), want 200 with 10400", rec.Code, rec.Body.String())
	}
	if rec := do(http.MethodGet, "/agent/v1/revision", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"revision":10400`) {
		t.Fatalf("GET revision = (%d, %q), want 200 with 10400", rec.Code, rec.Body.String())
	}
	// Lower revision must not regress held revision.
	if rec := do(http.MethodPut, "/agent/v1/config", `{"revision":5}`); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"revision":10400`) {
		t.Fatalf("monotonic PUT = (%d, %q), want 200 with 10400", rec.Code, rec.Body.String())
	}
}
