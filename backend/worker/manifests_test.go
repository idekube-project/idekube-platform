package worker

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"
	"k8s.io/apimachinery/pkg/api/resource"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

// The golden file holds what the Python implementation rendered for the same inputs.
type golden struct {
	Workspaces []struct {
		Name    string          `json:"name"`
		Spec    json.RawMessage `json:"spec"`
		Cluster json.RawMessage `json:"cluster"`
		Objects []any           `json:"objects"`
	} `json:"workspaces"`
	Volumes []struct {
		Name    string          `json:"name"`
		Spec    json.RawMessage `json:"spec"`
		Cluster json.RawMessage `json:"cluster"`
		Object  any             `json:"object"`
	} `json:"volumes"`
}

func cluster(t *testing.T, raw json.RawMessage) ClusterSettings {
	cfg := DefaultClusterSettings()
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func generic(t *testing.T, v any) any {
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// normalize removes what server-side apply treats as absent anyway (empty
// lists and maps), the namespace the API call carries, and spells
// quantities canonically.
func normalize(node any, key string) any {
	switch value := node.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, v := range value {
			if key == "metadata" && k == "namespace" {
				continue
			}
			if (k == "limits" || k == "requests") && v != nil {
				quantities := map[string]any{}
				for name, q := range v.(map[string]any) {
					quantity := resource.MustParse(q.(string))
					quantities[name] = quantity.String()
				}
				out[k] = quantities
				continue
			}
			if n := normalize(v, k); n != nil {
				out[k] = n
			}
		}
		if len(out) == 0 {
			return nil
		}
		return out
	case []any:
		if len(value) == 0 {
			return nil
		}
		out := make([]any, len(value))
		for i, v := range value {
			out[i] = normalize(v, key)
		}
		return out
	}
	return node
}

func TestObjectsMatchThePythonImplementation(t *testing.T) {
	raw, err := os.ReadFile("testdata/manifests.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases golden
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases.Workspaces {
		t.Run(c.Name, func(t *testing.T) {
			spec := &workerv1.WorkspaceSpec{}
			if err := protojson.Unmarshal(c.Spec, spec); err != nil {
				t.Fatal(err)
			}
			objects := BuildWorkspace(spec, cluster(t, c.Cluster), "ns")
			got := []any{generic(t, objects.Deployment), generic(t, objects.Service)}
			for _, ingress := range objects.Ingresses {
				got = append(got, generic(t, ingress))
			}
			compare(t, got, c.Objects)
		})
	}
	for _, c := range cases.Volumes {
		t.Run(c.Name, func(t *testing.T) {
			spec := &workerv1.VolumeSpec{}
			if err := protojson.Unmarshal(c.Spec, spec); err != nil {
				t.Fatal(err)
			}
			compare(t, []any{generic(t, BuildVolume(spec, cluster(t, c.Cluster), "ns"))}, []any{c.Object})
		})
	}
}

func compare(t *testing.T, got, want []any) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d objects, want %d", len(got), len(want))
	}
	for i := range got {
		g, w := normalize(got[i], ""), normalize(want[i], "")
		if !reflect.DeepEqual(g, w) {
			gotJSON, _ := json.MarshalIndent(g, "", " ")
			wantJSON, _ := json.MarshalIndent(w, "", " ")
			t.Fatalf("object %d differs\ngot:  %s\nwant: %s", i, gotJSON, wantJSON)
		}
	}
}

func TestMirrorsRewriteOnlyTheConfiguredRegistry(t *testing.T) {
	mirrors := map[string]string{"docker.io": "registry.local/hub", "ghcr.io": "registry.local/ghcr/"}
	for image, want := range map[string]string{
		"ubuntu:24.04":                 "registry.local/hub/library/ubuntu:24.04",
		"valkey/valkey:8":              "registry.local/hub/valkey/valkey:8",
		"ghcr.io/org/image@sha256:abc": "registry.local/ghcr/org/image@sha256:abc",
		"localhost:5000/image":         "localhost:5000/image",
		"quay.io/org/image":            "quay.io/org/image",
	} {
		if got := Mirrored(image, mirrors); got != want {
			t.Errorf("Mirrored(%q) = %q, want %q", image, got, want)
		}
	}
}
