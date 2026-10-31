package apitest_test

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"connectrpc.com/connect/v2/connectproto"
	"connectrpc.com/vanguard"
	"google.golang.org/protobuf/proto"

	"github.com/idekube-project/idekube-platform/internal/apitest"
	apitestv1 "github.com/idekube-project/idekube-platform/internal/apitest/gen/idekube/apitest/v1"
	"github.com/idekube-project/idekube-platform/internal/apitest/gen/idekube/apitest/v1/apitestv1connect"
	apiv1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/api/v1"
)

const getExampleRPCPath = "/api/" + apitestv1connect.ExampleServiceName + "/GetExample"

// newAPIServer mounts Connect, gRPC, and gRPC-Web under /api and the google.api.http aliases under /api/v1, all over HTTP/2.
func newAPIServer(t *testing.T, handler apitestv1connect.ExampleServiceHandler) *httptest.Server {
	t.Helper()
	server := connect.NewServer()
	apitestv1connect.RegisterExampleServiceHandler(server, handler)

	rpcMux := http.NewServeMux()
	connecthttp.Mount(rpcMux, server)
	restMux := http.NewServeMux()
	if err := vanguard.Mount(restMux, server); err != nil {
		t.Fatalf("mount REST aliases: %v", err)
	}
	mux := http.NewServeMux()
	mux.Handle("/api/v1/", restMux)
	mux.Handle("/api/", http.StripPrefix("/api", rpcMux))

	httpServer := httptest.NewUnstartedServer(mux)
	httpServer.EnableHTTP2 = true
	httpServer.StartTLS()
	t.Cleanup(httpServer.Close)
	return httpServer
}

func newErrorDetail(t *testing.T, reason string) *connect.ErrorDetail {
	t.Helper()
	detail, err := connectproto.NewErrorDetail(&apiv1.ErrorDetail{Reason: reason, Domain: "idekube", Metadata: map[string]string{"exampleId": "ex-1"}})
	if err != nil {
		t.Fatalf("build error detail: %v", err)
	}
	return detail
}

func doJSON(t *testing.T, client *http.Client, method, url, body string) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, url, strings.NewReader(body))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("decode response %q: %v", raw, err)
	}
	return res.StatusCode, decoded
}

func TestExampleRPCOverGRPC(t *testing.T) {
	httpServer := newAPIServer(t, apitest.NewExampleServer())
	client := apitestv1connect.NewExampleServiceClient(connect.NewClient(
		connecthttp.NewTransport(httpServer.Client(), httpServer.URL+"/api", connecthttp.WithGRPC()),
	))

	ctx, info := connect.NewClientContext(t.Context())
	res, err := client.UpdateExample(ctx, &apitestv1.UpdateExampleRequest{ExampleId: "ex-1", DisplayName: "renamed"})
	if err != nil {
		t.Fatalf("UpdateExample: %v", err)
	}
	if info.Protocol != "grpc" {
		t.Errorf("protocol = %q, want grpc", info.Protocol)
	}
	want := &apitestv1.Example{Id: "ex-1", DisplayName: "renamed"}
	if !proto.Equal(res.GetExample(), want) {
		t.Errorf("example = %v, want %v", res.GetExample(), want)
	}
}

func TestExampleRPCOverConnectJSON(t *testing.T) {
	httpServer := newAPIServer(t, apitest.NewExampleServer())

	status, body := doJSON(t, httpServer.Client(), http.MethodPost, httpServer.URL+getExampleRPCPath, `{"exampleId":"ex-1"}`)
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200; body %v", status, body)
	}
	example, _ := body["example"].(map[string]any)
	if example["id"] != "ex-1" || example["displayName"] != "ex-1" {
		t.Errorf("example = %v, want camelCase id and displayName of ex-1", example)
	}
}

func TestExampleRPCOverRESTAlias(t *testing.T) {
	httpServer := newAPIServer(t, apitest.NewExampleServer())

	status, body := doJSON(t, httpServer.Client(), http.MethodGet, httpServer.URL+"/api/v1/examples/ex-1", "")
	if status != http.StatusOK {
		t.Fatalf("GET status = %d, want 200; body %v", status, body)
	}
	if example, _ := body["example"].(map[string]any); example["id"] != "ex-1" {
		t.Errorf("GET example = %v, want id ex-1", example)
	}

	status, body = doJSON(t, httpServer.Client(), http.MethodPatch, httpServer.URL+"/api/v1/examples/ex-1", `{"displayName":"renamed"}`)
	if status != http.StatusOK {
		t.Fatalf("PATCH status = %d, want 200; body %v", status, body)
	}
	if example, _ := body["example"].(map[string]any); example["id"] != "ex-1" || example["displayName"] != "renamed" {
		t.Errorf("PATCH example = %v, want id ex-1 renamed", example)
	}
}

// The Connect protocol and the REST aliases both map codes to HTTP statuses with the Connect/gRPC-HTTP standard table.
func TestErrorDetailReachesEveryProtocol(t *testing.T) {
	tests := []struct {
		code       connect.Code
		reason     string
		httpStatus int
	}{
		{code: connect.CodeFailedPrecondition, reason: "EXAMPLE_NOT_READY", httpStatus: http.StatusBadRequest},
		{code: connect.CodeAlreadyExists, reason: "EXAMPLE_ALREADY_EXISTS", httpStatus: http.StatusConflict},
		{code: connect.CodePermissionDenied, reason: "PERMISSION_DENIED", httpStatus: http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.code.String(), func(t *testing.T) {
			handlerErr := connect.NewError(tt.code, "example failure").WithDetail(newErrorDetail(t, tt.reason))
			httpServer := newAPIServer(t, apitest.NewFailingExampleServer(handlerErr))

			t.Run("grpc", func(t *testing.T) {
				client := apitestv1connect.NewExampleServiceClient(connect.NewClient(
					connecthttp.NewTransport(httpServer.Client(), httpServer.URL+"/api", connecthttp.WithGRPC()),
				))
				_, err := client.GetExample(t.Context(), &apitestv1.GetExampleRequest{ExampleId: "ex-1"})
				if got := connect.CodeOf(err); got != tt.code {
					t.Fatalf("code = %v, want %v (err %v)", got, tt.code, err)
				}
				assertDetailReason(t, err, tt.reason)
			})

			t.Run("connect-json", func(t *testing.T) {
				status, body := doJSON(t, httpServer.Client(), http.MethodPost, httpServer.URL+getExampleRPCPath, `{"exampleId":"ex-1"}`)
				if status != tt.httpStatus {
					t.Errorf("status = %d, want %d", status, tt.httpStatus)
				}
				if body["code"] != tt.code.String() {
					t.Errorf("code = %v, want %v", body["code"], tt.code)
				}
				detail := firstDetail(t, body)
				if detail["type"] != "idekube.api.v1.ErrorDetail" {
					t.Fatalf("detail type = %v, want idekube.api.v1.ErrorDetail", detail["type"])
				}
				encoded, _ := detail["value"].(string)
				raw, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(encoded, "="))
				if err != nil {
					t.Fatalf("decode detail value: %v", err)
				}
				var errorDetail apiv1.ErrorDetail
				if err := proto.Unmarshal(raw, &errorDetail); err != nil {
					t.Fatalf("unmarshal detail: %v", err)
				}
				if errorDetail.GetReason() != tt.reason || errorDetail.GetDomain() != "idekube" {
					t.Errorf("detail = %v, want reason %s in domain idekube", &errorDetail, tt.reason)
				}
			})

			t.Run("rest", func(t *testing.T) {
				status, body := doJSON(t, httpServer.Client(), http.MethodGet, httpServer.URL+"/api/v1/examples/ex-1", "")
				if status != tt.httpStatus {
					t.Errorf("status = %d, want %d", status, tt.httpStatus)
				}
				detail := firstDetail(t, body)
				if detail["@type"] != "type.googleapis.com/idekube.api.v1.ErrorDetail" || detail["reason"] != tt.reason || detail["domain"] != "idekube" {
					t.Errorf("detail = %v, want ErrorDetail with reason %s in domain idekube", detail, tt.reason)
				}
			})
		})
	}
}

func assertDetailReason(t *testing.T, err error, reason string) {
	t.Helper()
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) {
		t.Fatalf("error %v is not a *connect.Error", err)
	}
	for _, detail := range connectErr.Details() {
		msg, err := connectproto.UnmarshalErrorDetail(detail)
		if err != nil {
			t.Fatalf("unmarshal detail: %v", err)
		}
		if errorDetail, ok := msg.(*apiv1.ErrorDetail); ok {
			if errorDetail.GetReason() != reason || errorDetail.GetDomain() != "idekube" {
				t.Errorf("detail = %v, want reason %s in domain idekube", errorDetail, reason)
			}
			return
		}
	}
	t.Fatalf("no idekube.api.v1.ErrorDetail in %v", connectErr.Details())
}

func firstDetail(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	details, _ := body["details"].([]any)
	if len(details) != 1 {
		t.Fatalf("details = %v, want exactly one", body["details"])
	}
	detail, _ := details[0].(map[string]any)
	return detail
}
