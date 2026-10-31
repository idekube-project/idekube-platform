package e2e_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/idekube-project/idekube-platform/internal/bootstrap"
	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/testsupport/devcluster"
	"github.com/idekube-project/idekube-platform/internal/testsupport/fixture"
)

// A procedure no service will ever declare.
const unknownProcedure = "/idekube.e2e.v1.ProbeService/Probe"

// The empty platform shell is up: every process is live and ready and exposes platform metrics, the API answers
// procedures it does not serve with not found whatever the protocol, and the database schema is current.
func TestPlatformShellIsReady(t *testing.T) {
	cluster := devcluster.Connect(t)
	pods := cluster.OpsPods(t)
	if len(pods) == 0 {
		t.Fatalf("service %s selects no pod", cluster.OpsService())
	}
	for _, pod := range pods {
		t.Run("ops/"+pod.Name, func(t *testing.T) {
			base := cluster.PodOpsBaseURL(t, pod)
			for _, path := range []string{"/healthz", "/readyz"} {
				if status, body := get(t, cluster.HTTPClient(), base+path); status != http.StatusOK {
					t.Errorf("GET %s of %s (%s): HTTP %d: %s", path, pod.Name, pod.Component, status, body)
				}
			}
			status, body := get(t, cluster.HTTPClient(), base+"/metrics")
			if status != http.StatusOK {
				t.Fatalf("GET /metrics of %s: HTTP %d", pod.Name, status)
			}
			if families := platformMetricFamilies(body); len(families) == 0 {
				t.Errorf("/metrics of %s (%s) exposes no idekube_ metric family", pod.Name, pod.Component)
			}
		})
	}

	t.Run("api does not serve unknown procedures", func(t *testing.T) {
		for name, options := range map[string][]connecthttp.Option{
			"connect":  nil,
			"grpc":     {connecthttp.WithGRPC()},
			"grpc-web": {connecthttp.WithGRPCWeb()},
		} {
			client := cluster.ConnectClient(t, options...)
			spec := connect.Spec{StreamType: connect.StreamTypeUnary, Procedure: unknownProcedure}
			if err := client.CallUnary(t.Context(), spec, &emptypb.Empty{}, &emptypb.Empty{}); connect.CodeOf(err) != connect.CodeUnimplemented {
				t.Errorf("%s call of %s without credentials: %v, want %s", name, unknownProcedure, err, connect.CodeUnimplemented)
			}
		}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, cluster.APIBaseURL(t)+devcluster.APIPathPrefix+unknownProcedure, strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := cluster.HTTPClient().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("POST %s%s: HTTP %d, want 404", devcluster.APIPathPrefix, unknownProcedure, resp.StatusCode)
		}
	})

	t.Run("database schema is current", func(t *testing.T) {
		defaults, err := fixture.Config().Load()
		if err != nil {
			t.Fatal(err)
		}
		migrator, err := db.NewMigrator(cluster.DatabaseDSN(t), bootstrap.SessionConfig(defaults.DB.Session), bootstrap.MigrationConfig(defaults.DB.Migration))
		if err != nil {
			t.Fatal(err)
		}
		status, err := migrator.Status(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if err := status.Check(); err != nil {
			t.Errorf("schema of the dev database: %v", err)
		}
	})
}

func get(t *testing.T, client *http.Client, target string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", target, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("GET %s: read the body: %v", target, err)
	}
	return resp.StatusCode, string(body)
}

// platformMetricFamilies are the idekube_ families that a Prometheus text exposition declares.
func platformMetricFamilies(exposition string) []string {
	var names []string
	for line := range strings.Lines(exposition) {
		fields := strings.Fields(line)
		if len(fields) >= 3 && fields[0] == "#" && fields[1] == "TYPE" && strings.HasPrefix(fields[2], "idekube_") {
			names = append(names, fields[2])
		}
	}
	return names
}
