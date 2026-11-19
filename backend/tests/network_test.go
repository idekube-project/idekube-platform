package tests

import (
	"net/http"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"
)

// network is the policy the worker was last given for a workspace, as JSON.
func (e *env) network(id string) string {
	e.t.Helper()
	spec := e.driver.workspace(id)
	if spec.Network == nil {
		return ""
	}
	raw, err := protojson.Marshal(spec.Network)
	if err != nil {
		e.t.Fatal(err)
	}
	return string(raw)
}

func TestTheRulesOfAWorkspaceComeAfterTheAdministrators(t *testing.T) {
	e := setup(t)
	admin := e.admin()
	template := e.template()
	one := e.workspace(admin, template, map[string]any{"name": "one"})["id"].(string)
	two := e.workspace(admin, template, map[string]any{"name": "two"})["id"].(string)
	e.reconcile()
	expect(t, e.network(one), "")

	// On, a workspace is reached by its worker alone, and reaches anything.
	expect(t, e.turn("network", true).status, http.StatusOK)
	e.reconcile()
	expect(t, e.network(one), `{"egress":[{}]}`)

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
	expect(t, put.get("admin", 0, "ports").(string), "22")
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

	// Off, workspaces are unrestricted again.
	expect(t, e.turn("network", false).status, http.StatusOK)
	e.reconcile()
	expect(t, e.network(one), "")
	expect(t, e.GET(path, admin).status, http.StatusNotFound)
}
