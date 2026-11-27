package tests

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

// network is the policy the worker was last given for a workspace, as JSON.
func (e *env) network(id string) string {
	e.t.Helper()
	return policyOf(e.t, e.driver.workspace(id))
}

func policyOf(t *testing.T, spec *workerv1.WorkspaceSpec) string {
	t.Helper()
	if spec.Network == nil {
		return ""
	}
	raw, err := protojson.Marshal(spec.Network)
	if err != nil {
		t.Fatal(err)
	}
	// protojson spaces its output at random.
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		t.Fatal(err)
	}
	return compact.String()
}

func TestNetwork_RulesOfWorkspaceComeAfterPlatformAndWorker(t *testing.T) {
	e := setup(t)
	admin := e.admin()
	template := e.template()
	one := e.workspace(admin, template, map[string]any{"name": "one"})["id"].(string)
	two := e.workspace(admin, template, map[string]any{"name": "two"})["id"].(string)
	e.reconcile()
	// By default a workspace is reached by its worker alone, and reaches public addresses (private/IMDS CIDRs denied).
	expect(t, e.network(one), `{"egress":[{"peers":[{"addresses":{"cidr":"0.0.0.0/0","except":["10.0.0.0/8","100.64.0.0/10","169.254.0.0/16","172.16.0.0/12","192.168.0.0/16"]}},{"addresses":{"cidr":"::/0","except":["fc00::/7","fe80::/10"]}}]}]}`)

	// Administrators' rules apply to every running workspace at once.
	set := e.PATCH("/v1/settings/network", admin, map[string]any{"rules": []map[string]any{
		{"direction": "ingress", "action": "deny", "protocol": "tcp", "ports": "22", "peer": "workspaces"},
		{"direction": "egress", "action": "deny", "protocol": "any", "peer": "169.254.169.254"},
	}})
	expect(t, set.status, http.StatusOK, set.body)
	e.reconcile()
	expect(t, e.network(two), `{"egress":[{"peers":[{"addresses":{"cidr":"0.0.0.0/0","except":["169.254.169.254/32"]}},{"addresses":{"cidr":"::/0"}}]}]}`)
	refused := e.PATCH("/v1/settings/network", admin, map[string]any{"rules": []map[string]any{
		{"direction": "egress", "action": "deny", "protocol": "any", "peer": "10.0.0.1/8"},
	}})
	expect(t, refused.status, http.StatusUnprocessableEntity, refused.body)

	// A workspace's own rules come after: SSH stays shut.
	path := "/v1/workspaces/" + one + "/network"
	put := e.PUT(path, admin, map[string]any{"rules": []map[string]any{
		{"protocol": "tcp", "ports": "", "peer": two, "note": "the database"},
	}})
	expect(t, put.status, http.StatusOK, put.body)
	expect(t, put.get("rules", 0, "peer_name").(string), "two")
	expect(t, put.get("platform", 0, "ports").(string), "22")
	e.reconcile()
	expect(t, e.network(one), `{"ingress":[{"peers":[{"workspaces":{"team":"`+e.personal(admin)+`","ids":["`+two+`"]}}],`+
		`"ports":[{"protocol":"PROTOCOL_TCP","first":1,"last":21},{"protocol":"PROTOCOL_TCP","first":23,"last":65535}]}],`+
		`"egress":[{"peers":[{"addresses":{"cidr":"0.0.0.0/0","except":["169.254.169.254/32"]}},{"addresses":{"cidr":"::/0"}}]}]}`)

	// Peers are of the workspace's team, and not itself.
	alice := e.alice()
	theirs := e.workspace(alice, template, map[string]any{"name": "theirs"})["id"].(string)
	for _, peer := range []string{theirs, one, "nowhere"} {
		bad := e.PUT(path, admin, map[string]any{"rules": []map[string]any{{"protocol": "any", "peer": peer}}})
		expect(t, bad.status, http.StatusUnprocessableEntity, bad.body)
	}
	expect(t, e.GET(path, alice).status, http.StatusNotFound)
	expect(t, e.PUT("/v1/workspaces/"+theirs+"/network", alice, map[string]any{"rules": []map[string]any{
		{"protocol": "udp", "ports": "70000", "peer": "team"},
	}}).status, http.StatusUnprocessableEntity)

	// A deleted peer takes the rules about it along.
	expect(t, e.DELETE("/v1/workspaces/"+two, admin).status, http.StatusNoContent)
	e.reconcile()
	expect(t, len(e.GET(path, admin).get("rules").([]any)), 0)

	// A worker's rules come between the platform's and the workspace's, and
	// only for the worker's workspaces.
	remote := e.enroll("remote", "ws.remote.example.org")
	far := e.workspace(admin, template, map[string]any{"name": "far", "worker_id": remote.id})["id"].(string)
	local := e.GET("/v1/workspaces/"+one, admin).get("worker", "id").(string)
	set = e.PUT("/v1/network/workers/"+local, admin, map[string]any{"rules": []map[string]any{
		{"direction": "ingress", "action": "allow", "protocol": "tcp", "ports": "22", "peer": "team", "note": "shadowed"},
		{"direction": "ingress", "action": "allow", "protocol": "tcp", "ports": "8080", "peer": "team"},
		{"direction": "egress", "action": "deny", "protocol": "any", "peer": "10.0.0.0/8"},
	}})
	expect(t, set.status, http.StatusOK, set.body)
	e.reconcile()
	team := e.personal(admin)
	expect(t, e.network(one), `{"ingress":[{"peers":[{"workspaces":{"team":"`+team+`"}}],"ports":[{"protocol":"PROTOCOL_TCP","first":8080,"last":8080}]}],`+
		`"egress":[{"peers":[{"addresses":{"cidr":"0.0.0.0/0","except":["10.0.0.0/8","169.254.169.254/32"]}},{"addresses":{"cidr":"::/0"}}]}]}`)
	expect(t, policyOf(t, remote.workspace(far)), `{"egress":[{"peers":[{"addresses":{"cidr":"0.0.0.0/0","except":["169.254.169.254/32"]}},{"addresses":{"cidr":"::/0"}}]}]}`)
	seen := e.GET(path, admin)
	expect(t, seen.get("worker", 1, "ports").(string), "8080")
	listed := e.GET("/v1/network/workers", admin)
	expect(t, listed.status, http.StatusOK, listed.body)
	expect(t, len(listed.get().([]any)), 2)
	expect(t, e.PUT("/v1/network/workers/"+local, admin, map[string]any{"rules": []map[string]any{
		{"direction": "ingress", "action": "allow", "protocol": "tcp", "peer": "10.0.0.0/8"},
	}}).status, http.StatusUnprocessableEntity)
	expect(t, e.PUT("/v1/network/workers/00000000-0000-0000-0000-000000000000", admin, map[string]any{"rules": []any{}}).status, http.StatusNotFound)
	expect(t, e.GET("/v1/network/workers", alice).status, http.StatusForbidden)

	// Without isolation, workspaces are unrestricted, and isolated again with it.
	expect(t, e.PATCH("/v1/settings/network", admin, map[string]any{"isolation": false}).status, http.StatusOK)
	e.reconcile()
	expect(t, e.network(one), "")
	expect(t, e.PATCH("/v1/settings/network", admin, map[string]any{"isolation": true}).status, http.StatusOK)
	e.reconcile()
	if e.network(one) == "" {
		t.Fatal("the workspace stays unrestricted")
	}
	// A replica whose copy of the settings is behind applies what committed
	// with the request to apply again, not its copy.
	e.exec(`UPDATE settings SET value = value || '{"isolation": false}' WHERE name = 'network'`)
	e.exec(`UPDATE workspaces SET generation = generation + 1 WHERE deleted_at IS NULL`)
	e.reconcile()
	expect(t, e.network(one), "")
}
