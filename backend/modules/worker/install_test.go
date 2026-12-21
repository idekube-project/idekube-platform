package worker

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"go.yaml.in/yaml/v3"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/platform"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	coremigrations "github.com/idekube-project/idekube-platform/backend/migrations"
)

type parsedManifestDoc struct {
	APIVersion string         `yaml:"apiVersion"`
	Kind       string         `yaml:"kind"`
	Metadata   map[string]any `yaml:"metadata"`
	Spec       map[string]any `yaml:"spec"`
	Rules      []any          `yaml:"rules"`
	Data       map[string]any `yaml:"data"`
	StringData map[string]any `yaml:"stringData"`
}

func decodeManifestDocs(t *testing.T, raw string) []parsedManifestDoc {
	t.Helper()
	dec := yaml.NewDecoder(strings.NewReader(raw))
	var docs []parsedManifestDoc
	for {
		var d parsedManifestDoc
		err := dec.Decode(&d)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("failed to decode manifest YAML document #%d: %v\n%s", len(docs)+1, err, raw)
		}
		if d.Kind != "" {
			docs = append(docs, d)
		}
	}
	return docs
}

func findDoc(docs []parsedManifestDoc, kind, name string) (parsedManifestDoc, bool) {
	for _, d := range docs {
		if d.Kind != kind {
			continue
		}
		if name == "" || d.Metadata["name"] == name {
			return d, true
		}
	}
	return parsedManifestDoc{}, false
}

func TestRenderInstallDefaultsHaveZeroNginxAndZeroNodesProxy(t *testing.T) {
	t.Parallel()

	art, err := RenderInstallArtifacts("gpu-a", InstallConfig{}, "", "", "dev")
	if err != nil {
		t.Fatalf("RenderInstallArtifacts: %v", err)
	}

	eff := art.EffectiveConfig
	if eff.ReleaseNamespace != "idekube-gpu-a" || eff.WorkspaceNamespace != "gpu-a-workspaces" {
		t.Fatalf("unexpected namespaces: release=%q workspace=%q", eff.ReleaseNamespace, eff.WorkspaceNamespace)
	}
	if eff.AgentReplicas != 2 || eff.ExposureMode != ExposureIngress || eff.IngressPreset != IngressPresetClusterDefault {
		t.Fatalf("unexpected defaults: %+v", eff)
	}
	if eff.IngressClass != "" || eff.IngressNamespace != "" || len(eff.IngressAnnotations) != 0 {
		t.Fatalf("default config must not assume nginx or ingress-nginx: %+v", eff)
	}
	if eff.WorkspaceDomain != "" || eff.WorkspaceScheme != SchemeHTTPS {
		t.Fatalf("default domain/scheme unexpected: domain=%q scheme=%q", eff.WorkspaceDomain, eff.WorkspaceScheme)
	}
	if eff.TrustedHops == nil || *eff.TrustedHops != 1 {
		t.Fatalf("default trusted_hops = %v, want 1", eff.TrustedHops)
	}
	if eff.NetworkPolicyEnabled == nil || !*eff.NetworkPolicyEnabled {
		t.Fatalf("default network_policy_enabled = %v, want true", eff.NetworkPolicyEnabled)
	}

	// Must never hardcode nginx, ingress-nginx, ws.example.org, or nodes/proxy.
	for name, blob := range map[string]string{
		"helm_command":  art.HelmCommand,
		"values_yaml":   art.ValuesYAML,
		"manifest_yaml": art.ManifestYAML,
	} {
		for _, forbidden := range []string{"nginx", "ingress-nginx", "ws.example.org", "nodes/proxy"} {
			if strings.Contains(strings.ToLower(blob), forbidden) {
				t.Errorf("%s contains forbidden default %q:\n%s", name, forbidden, blob)
			}
		}
	}

	// Placeholder token and URL must be shell-quoted so < and > are never shell redirects.
	if !strings.Contains(art.HelmCommand, "--set-string 'token=<YOUR_TOKEN>'") {
		t.Errorf("helm_command did not quote placeholder token with --set-string:\n%s", art.HelmCommand)
	}
	if !strings.Contains(art.HelmCommand, "'controlPlane.url=<CONTROL_PLANE_URL>'") {
		t.Errorf("helm_command did not quote placeholder control plane URL:\n%s", art.HelmCommand)
	}
	if strings.Contains(art.HelmCommand, "--version") {
		t.Errorf("dev version must omit --version:\n%s", art.HelmCommand)
	}

	// Warnings cover every missing prerequisite on an empty config.
	for _, want := range []string{
		WarnControlPlaneUnset,
		WarnDomainMissing,
		WarnTLSSecretMissing,
		WarnIngressNamespaceMissing,
		WarnVersionUnpinned,
	} {
		if !slices.Contains(art.Warnings, want) {
			t.Errorf("warnings %v missing %q", art.Warnings, want)
		}
	}

	// Verify manifest security and chart alignment invariants.
	docs := decodeManifestDocs(t, art.ManifestYAML)
	if _, ok := findDoc(docs, "Ingress", "gpu-a-agent-gateway"); ok {
		t.Fatal("Ingress must not be emitted when workspace_domain is empty")
	}
	cr, ok := findDoc(docs, "ClusterRole", "gpu-a-agent-idekube-gpu-a")
	if !ok {
		t.Fatal("missing ClusterRole")
	}
	crYAML, _ := yaml.Marshal(cr.Rules)
	for _, want := range []string{"nodes/stats", "nodes/metrics", "get", "list", "watch"} {
		if !strings.Contains(string(crYAML), want) {
			t.Errorf("ClusterRole rules missing %q:\n%s", want, crYAML)
		}
	}
	if strings.Contains(string(crYAML), "nodes/proxy") {
		t.Fatalf("ClusterRole must never grant nodes/proxy:\n%s", crYAML)
	}

	if _, ok := findDoc(docs, "Role", "gpu-a-agent-peers"); !ok {
		t.Fatal("missing -peers Role for Rendezvous sharding")
	}
	if _, ok := findDoc(docs, "RoleBinding", "gpu-a-agent-peers"); !ok {
		t.Fatal("missing -peers RoleBinding for Rendezvous sharding")
	}
	if _, ok := findDoc(docs, "PodDisruptionBudget", "gpu-a-agent"); !ok {
		t.Fatal("missing PodDisruptionBudget for 2 replicas")
	}

	dep, ok := findDoc(docs, "Deployment", "gpu-a-agent")
	if !ok {
		t.Fatal("missing Deployment")
	}
	depYAML, _ := yaml.Marshal(dep)
	for _, want := range []string{
		"RuntimeDefault",
		"startupProbe",
		"readinessProbe",
		"livenessProbe",
		"limits:",
		"idekube.io/sidecar-sharding: v1",
		"containerPort: 9091",
		"containerPort: 9902",
	} {
		if !strings.Contains(string(depYAML), want) {
			t.Errorf("Deployment missing %q:\n%s", want, depYAML)
		}
	}

	np, ok := findDoc(docs, "NetworkPolicy", "gpu-a-agent")
	if !ok {
		t.Fatal("missing NetworkPolicy")
	}
	npYAML, _ := yaml.Marshal(np)
	if !strings.Contains(string(npYAML), "operator: NotIn") || !strings.Contains(string(npYAML), "gpu-a-workspaces") {
		t.Errorf("default ingress NetworkPolicy should exclude workspace namespace when ingress_namespace is empty:\n%s", npYAML)
	}
}

func TestRenderInstallAllExposureModes(t *testing.T) {
	t.Parallel()

	caCertPEM, _, err := generateCA("test-ca", time.Now().UTC())
	if err != nil {
		t.Fatalf("generateCA: %v", err)
	}
	npOff := false
	hopsZero := 0

	t.Run("ingress cluster_default omits ingressClassName", func(t *testing.T) {
		art, err := RenderInstallArtifacts("eu-west", InstallConfig{
			ExposureMode:     ExposureIngress,
			IngressPreset:    IngressPresetClusterDefault,
			IngressNamespace: "traefik-system",
			WorkspaceDomain:  "ws.eu.example.com",
			TLSSecret:        "ws-eu-tls",
		}, "idkw_secret123", "https://idekube.example.com", "v0.4.2")
		if err != nil {
			t.Fatalf("RenderInstallArtifacts: %v", err)
		}
		if !strings.Contains(art.HelmCommand, "--version 0.4.2") {
			t.Errorf("expected pinned --version 0.4.2:\n%s", art.HelmCommand)
		}
		if strings.Contains(art.HelmCommand, "nginx") || strings.Contains(art.HelmCommand, "className") {
			t.Errorf("cluster_default must not emit className or nginx:\n%s", art.HelmCommand)
		}
		if !strings.Contains(art.HelmCommand, "--set networkPolicy.ingressNamespace=traefik-system") {
			t.Errorf("expected explicit ingressNamespace:\n%s", art.HelmCommand)
		}
		if !slices.Contains(art.Warnings, WarnCSPConnectSrcRequired) {
			t.Errorf("remote worker with domain should emit %s, got %v", WarnCSPConnectSrcRequired, art.Warnings)
		}
		if slices.Contains(art.Warnings, WarnIngressNamespaceMissing) || slices.Contains(art.Warnings, WarnTLSSecretMissing) || slices.Contains(art.Warnings, WarnVersionUnpinned) {
			t.Errorf("unexpected warnings: %v", art.Warnings)
		}

		docs := decodeManifestDocs(t, art.ManifestYAML)
		ing, ok := findDoc(docs, "Ingress", "eu-west-agent-gateway")
		if !ok {
			t.Fatal("missing Ingress")
		}
		if _, hasClass := ing.Spec["ingressClassName"]; hasClass {
			t.Fatalf("empty ingress_class must omit ingressClassName completely, got %v", ing.Spec["ingressClassName"])
		}
		ingYAML, _ := yaml.Marshal(ing)
		if !strings.Contains(string(ingYAML), "secretName: ws-eu-tls") || !strings.Contains(string(ingYAML), "*.ws.eu.example.com") {
			t.Errorf("Ingress missing TLS/host:\n%s", ingYAML)
		}
		np, ok := findDoc(docs, "NetworkPolicy", "eu-west-agent")
		if !ok {
			t.Fatal("missing NetworkPolicy")
		}
		npYAML, _ := yaml.Marshal(np)
		if !strings.Contains(string(npYAML), "kubernetes.io/metadata.name: traefik-system") {
			t.Errorf("NetworkPolicy missing explicit ingress namespace:\n%s", npYAML)
		}
	})

	t.Run("ingress nginx preset applies standard annotations unless overridden", func(t *testing.T) {
		art, err := RenderInstallArtifacts("lab", InstallConfig{
			ExposureMode:    ExposureIngress,
			IngressPreset:   IngressPresetNginx,
			WorkspaceDomain: "ws.lab.example.com",
			TLSSecret:       "lab-tls",
		}, "idkw_tok", "https://cp.example.com", "v1.0.0")
		if err != nil {
			t.Fatalf("RenderInstallArtifacts: %v", err)
		}
		if art.EffectiveConfig.IngressClass != "nginx" {
			t.Fatalf("IngressClass = %q, want nginx", art.EffectiveConfig.IngressClass)
		}
		if art.EffectiveConfig.IngressNamespace != "" {
			t.Fatalf("nginx preset must not silently set ingress_namespace, got %q", art.EffectiveConfig.IngressNamespace)
		}
		for _, key := range []string{
			"nginx.ingress.kubernetes.io/proxy-body-size",
			"nginx.ingress.kubernetes.io/proxy-read-timeout",
			"nginx.ingress.kubernetes.io/proxy-send-timeout",
		} {
			if art.EffectiveConfig.IngressAnnotations[key] == "" {
				t.Errorf("missing default nginx annotation %q", key)
			}
		}
		if !strings.Contains(art.HelmCommand, "--set gateway.ingress.className=nginx") {
			t.Errorf("helm_command missing className=nginx:\n%s", art.HelmCommand)
		}
		docs := decodeManifestDocs(t, art.ManifestYAML)
		ing, ok := findDoc(docs, "Ingress", "lab-agent-gateway")
		if !ok || ing.Spec["ingressClassName"] != "nginx" {
			t.Fatalf("Ingress missing ingressClassName=nginx: %+v", ing)
		}

		// Custom annotations override defaults cleanly.
		custom, err := RenderInstallArtifacts("lab", InstallConfig{
			ExposureMode:       ExposureIngress,
			IngressPreset:      IngressPresetNginx,
			IngressAnnotations: map[string]string{"nginx.ingress.kubernetes.io/proxy-body-size": "64m"},
			WorkspaceDomain:    "ws.lab.example.com",
		}, "idkw_tok", "https://cp.example.com", "v1.0.0")
		if err != nil {
			t.Fatalf("custom annotations render: %v", err)
		}
		if len(custom.EffectiveConfig.IngressAnnotations) != 1 || custom.EffectiveConfig.IngressAnnotations["nginx.ingress.kubernetes.io/proxy-body-size"] != "64m" {
			t.Fatalf("custom annotations not respected: %+v", custom.EffectiveConfig.IngressAnnotations)
		}
	})

	t.Run("loadbalancer with direct TLS, CA bundle, existing secret, and gateway_from", func(t *testing.T) {
		art, err := RenderInstallArtifacts("gpu-lb", InstallConfig{
			ReleaseNamespace:   "workers-prod",
			WorkspaceNamespace: "workloads-prod",
			AgentReplicas:      3,
			ControlPlaneURL:    "https://cp.internal.example.com",
			CABundle:           caCertPEM,
			ImageRegistry:      "registry.internal:5000/mirror",
			ImagePullSecret:    "regcred",
			KubeletInsecureTLS: true,
			ExposureMode:       ExposureLoadBalancer,
			WorkspaceDomain:    "ws.gpu.example.com",
			TLSSecret:          "wildcard-tls",
			GatewayFrom:        []string{"0.0.0.0/0", "10.20.0.0/16"},
			ExistingSecret:     "precreated-worker-token",
		}, "", "", "v0.5.0")
		if err != nil {
			t.Fatalf("RenderInstallArtifacts: %v", err)
		}
		if !strings.Contains(art.HelmCommand, "--set gateway.service.type=LoadBalancer") {
			t.Errorf("helm_command missing LoadBalancer:\n%s", art.HelmCommand)
		}
		if !strings.Contains(art.HelmCommand, "--set existingSecret=precreated-worker-token") || strings.Contains(art.HelmCommand, "token=") {
			t.Errorf("helm_command should use existingSecret:\n%s", art.HelmCommand)
		}
		if !strings.Contains(art.HelmCommand, "--set-file controlPlane.caBundle=ca.crt") {
			t.Errorf("helm_command missing caBundle flag:\n%s", art.HelmCommand)
		}
		if slices.Contains(art.Warnings, WarnGatewayFromMissing) {
			t.Errorf("unexpected gateway_from_missing warning: %v", art.Warnings)
		}

		docs := decodeManifestDocs(t, art.ManifestYAML)
		if _, ok := findDoc(docs, "Ingress", ""); ok {
			t.Fatal("LoadBalancer mode must not emit Ingress")
		}
		if _, ok := findDoc(docs, "Secret", "gpu-lb-agent"); ok {
			t.Fatal("existing_secret mode must not emit token Secret")
		}
		if _, ok := findDoc(docs, "ConfigMap", "gpu-lb-agent-ca"); !ok {
			t.Fatal("ca_bundle must emit -ca ConfigMap")
		}
		svc, ok := findDoc(docs, "Service", "gpu-lb-agent-gateway")
		if !ok || svc.Spec["type"] != "LoadBalancer" {
			t.Fatalf("gateway Service not LoadBalancer: %+v", svc)
		}
		svcYAML, _ := yaml.Marshal(svc)
		if !strings.Contains(string(svcYAML), "port: 443") {
			t.Errorf("LoadBalancer with TLS secret should serve port 443:\n%s", svcYAML)
		}
		gwCM, ok := findDoc(docs, "ConfigMap", "gpu-lb-agent-gateway")
		if !ok {
			t.Fatal("missing gateway ConfigMap")
		}
		envoyCfg, _ := gwCM.Data["envoy.yaml"].(string)
		if !strings.Contains(envoyCfg, "port_value: 8443") || !strings.Contains(envoyCfg, "DownstreamTlsContext") || !strings.Contains(envoyCfg, "xff_num_trusted_hops: 0") {
			t.Errorf("direct TLS envoy.yaml invalid:\n%s", envoyCfg)
		}
		dep, ok := findDoc(docs, "Deployment", "gpu-lb-agent")
		if !ok {
			t.Fatal("missing Deployment")
		}
		depYAML, _ := yaml.Marshal(dep)
		for _, want := range []string{
			"registry.internal:5000/mirror/idekube-project/idekube-platform-agent:v0.5.0",
			"registry.internal:5000/mirror/envoyproxy/envoy:" + envoyTag,
			"name: regcred",
			"IDEKUBE_KUBELET_INSECURE_TLS",
			"IDEKUBE_CA_FILE",
			"secretName: precreated-worker-token",
			"secretName: wildcard-tls",
			"mountPath: /etc/envoy/tls",
		} {
			if !strings.Contains(string(depYAML), want) {
				t.Errorf("Deployment missing %q:\n%s", want, depYAML)
			}
		}
		np, ok := findDoc(docs, "NetworkPolicy", "gpu-lb-agent")
		if !ok {
			t.Fatal("missing NetworkPolicy")
		}
		npYAML, _ := yaml.Marshal(np)
		if !strings.Contains(string(npYAML), "cidr: 0.0.0.0/0") || !strings.Contains(string(npYAML), "cidr: 10.20.0.0/16") {
			t.Errorf("NetworkPolicy missing gateway_from CIDRs:\n%s", npYAML)
		}
	})

	t.Run("nodeport http without tls and single replica", func(t *testing.T) {
		art, err := RenderInstallArtifacts("dev-np", InstallConfig{
			AgentReplicas:    1,
			ControlPlaneURL:  "http://localhost:8080",
			ExposureMode:     ExposureNodePort,
			WorkspaceDomain:  "ws.127.0.0.1.nip.io",
			WorkspaceScheme:  SchemeHTTP,
			ExistingCASecret: "corp-ca",
		}, "idkw_np", "", "dev")
		if err != nil {
			t.Fatalf("RenderInstallArtifacts: %v", err)
		}
		if !art.EffectiveConfig.ControlPlaneInsecure {
			t.Fatal("http:// control plane URL must auto-enable control_plane_insecure")
		}
		for _, want := range []string{WarnControlPlaneLocalhost, WarnControlPlaneHTTP, WarnGatewayFromMissing} {
			if !slices.Contains(art.Warnings, want) {
				t.Errorf("warnings %v missing %q", art.Warnings, want)
			}
		}
		if slices.Contains(art.Warnings, WarnTLSSecretMissing) {
			t.Errorf("http scheme must not warn tls_secret_missing: %v", art.Warnings)
		}
		docs := decodeManifestDocs(t, art.ManifestYAML)
		if _, ok := findDoc(docs, "PodDisruptionBudget", ""); ok {
			t.Fatal("single replica must omit PodDisruptionBudget")
		}
		if _, ok := findDoc(docs, "ConfigMap", "dev-np-agent-ca"); ok {
			t.Fatal("existing_ca_secret must not emit -ca ConfigMap")
		}
		svc, ok := findDoc(docs, "Service", "dev-np-agent-gateway")
		if !ok || svc.Spec["type"] != "NodePort" {
			t.Fatalf("expected NodePort Service: %+v", svc)
		}
	})

	t.Run("clusterip with network policy disabled", func(t *testing.T) {
		art, err := RenderInstallArtifacts("edge", InstallConfig{
			ExposureMode:         ExposureClusterIP,
			WorkspaceDomain:      "ws.edge.example.com",
			TLSSecret:            "edge-tls",
			TrustedHops:          &hopsZero,
			NetworkPolicyEnabled: &npOff,
		}, "idkw_edge", "https://cp.example.com", "v0.3.0")
		if err != nil {
			t.Fatalf("RenderInstallArtifacts: %v", err)
		}
		if !slices.Contains(art.Warnings, WarnGatewayUnreachableCluster) {
			t.Errorf("clusterip mode must emit %s, got %v", WarnGatewayUnreachableCluster, art.Warnings)
		}
		if slices.Contains(art.Warnings, WarnGatewayFromMissing) {
			t.Errorf("networkPolicy disabled must not warn gateway_from_missing: %v", art.Warnings)
		}
		if !strings.Contains(art.HelmCommand, "--set networkPolicy.enabled=false") {
			t.Errorf("helm_command missing networkPolicy.enabled=false:\n%s", art.HelmCommand)
		}
		docs := decodeManifestDocs(t, art.ManifestYAML)
		if _, ok := findDoc(docs, "NetworkPolicy", ""); ok {
			t.Fatal("NetworkPolicy must be omitted when network_policy_enabled is false")
		}
		if _, ok := findDoc(docs, "Ingress", ""); ok {
			t.Fatal("ClusterIP mode must omit Ingress")
		}
	})
}

func TestRenderedValuesYAMLPassesHelmTemplate(t *testing.T) {
	helmPath, err := exec.LookPath("helm")
	if err != nil {
		t.Skip("helm binary not installed")
	}
	chartDir := filepath.Join("..", "..", "..", "deploy", "helm", "idekube-platform", "charts", "idekube-worker")
	if _, err := os.Stat(filepath.Join(chartDir, "Chart.yaml")); err != nil {
		t.Skipf("worker chart not found at %s: %v", chartDir, err)
	}

	modes := []struct {
		name string
		cfg  InstallConfig
	}{
		{
			name: "ingress-default",
			cfg: InstallConfig{
				ControlPlaneURL: "https://cp.example.com",
				ExposureMode:    ExposureIngress,
				WorkspaceDomain: "ws.default.example.com",
				TLSSecret:       "tls-default",
			},
		},
		{
			name: "ingress-nginx",
			cfg: InstallConfig{
				ControlPlaneURL:  "https://cp.example.com",
				ExposureMode:     ExposureIngress,
				IngressPreset:    IngressPresetNginx,
				IngressNamespace: "ingress-nginx",
				WorkspaceDomain:  "ws.nginx.example.com",
				TLSSecret:        "tls-nginx",
			},
		},
		{
			name: "loadbalancer",
			cfg: InstallConfig{
				ControlPlaneURL:  "https://cp.example.com",
				ExistingCASecret: "cp-ca-secret",
				ExposureMode:     ExposureLoadBalancer,
				WorkspaceDomain:  "ws.lb.example.com",
				TLSSecret:        "tls-lb",
				GatewayFrom:      []string{"0.0.0.0/0"},
			},
		},
		{
			name: "nodeport",
			cfg: InstallConfig{
				ControlPlaneURL: "https://cp.example.com",
				ExposureMode:    ExposureNodePort,
				WorkspaceDomain: "ws.np.example.com",
				WorkspaceScheme: SchemeHTTP,
			},
		},
		{
			name: "clusterip",
			cfg: InstallConfig{
				ControlPlaneURL: "https://cp.example.com",
				ExposureMode:    ExposureClusterIP,
				WorkspaceDomain: "ws.cip.example.com",
				ExistingSecret:  "worker-ext-secret",
			},
		},
	}

	for _, tc := range modes {
		t.Run(tc.name, func(t *testing.T) {
			art, err := RenderInstallArtifacts(tc.name, tc.cfg, "idkw_helmtest", "", "v0.4.0")
			if err != nil {
				t.Fatalf("RenderInstallArtifacts: %v", err)
			}
			tmp := filepath.Join(t.TempDir(), "values.yaml")
			if err := os.WriteFile(tmp, []byte(art.ValuesYAML), 0o600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(t.Context(), helmPath, "template", tc.name, chartDir, "-f", tmp)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("helm template failed for %s: %v\nvalues.yaml:\n%s\noutput:\n%s", tc.name, err, art.ValuesYAML, out)
			}
			if tc.name == "ingress-default" && strings.Contains(string(out), "ingressClassName") {
				t.Fatalf("helm template emitted ingressClassName when empty:\n%s", out)
			}
		})
	}
}

func TestRenderInstallEscapesHelmJSONAnnotationsAndToken(t *testing.T) {
	t.Parallel()

	wantAnnotations := map[string]string{
		"example.com/json":                       `{"a":1}`,
		"alb.ingress.kubernetes.io/listen-ports": `[{"HTTP": 80}, {"HTTPS": 443}]`,
		"example.com/special":                    `a,b\c'd`,
	}
	wantToken := "012345"

	art, err := RenderInstallArtifacts("esc", InstallConfig{
		ControlPlaneURL:    "https://cp.example.com",
		ExposureMode:       ExposureIngress,
		IngressPreset:      IngressPresetALB,
		IngressAnnotations: wantAnnotations,
		WorkspaceDomain:    "ws.esc.example.com",
		TLSSecret:          "esc-tls",
	}, wantToken, "", "dev")
	if err != nil {
		t.Fatalf("RenderInstallArtifacts: %v", err)
	}

	if !strings.Contains(art.HelmCommand, "--set-string token="+wantToken) {
		t.Errorf("helm_command should pass token via --set-string:\n%s", art.HelmCommand)
	}
	if !strings.Contains(art.HelmCommand, `\{`) || !strings.Contains(art.HelmCommand, `\}`) {
		t.Errorf("helm_command must escape braces in annotation values:\n%s", art.HelmCommand)
	}

	helmPath, err := exec.LookPath("helm")
	if err != nil {
		t.Skip("helm binary not installed")
	}
	chartDir := filepath.Join("..", "..", "..", "deploy", "helm", "idekube-platform", "charts", "idekube-worker")
	if _, err := os.Stat(filepath.Join(chartDir, "Chart.yaml")); err != nil {
		t.Skipf("worker chart not found at %s: %v", chartDir, err)
	}

	// Execute the rendered --set / --set-string flags verbatim through sh + helm template.
	templateCmd := strings.Replace(art.HelmCommand, "helm upgrade --install ", shellArg(helmPath)+" template ", 1)
	templateCmd = strings.Replace(templateCmd, workerChartOCI, shellArg(chartDir), 1)
	templateCmd = strings.Replace(templateCmd, " --create-namespace", "", 1)
	cmd := exec.CommandContext(t.Context(), "sh", "-c", templateCmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("helm template failed for rendered helm_command: %v\ncmd:\n%s\noutput:\n%s", err, templateCmd, out)
	}

	docs := decodeManifestDocs(t, string(out))
	ing, ok := findDoc(docs, "Ingress", "esc-agent-gateway")
	if !ok {
		t.Fatalf("missing Ingress in helm template output:\n%s", out)
	}
	gotAnnotations, _ := ing.Metadata["annotations"].(map[string]any)
	for k, want := range wantAnnotations {
		got, _ := gotAnnotations[k].(string)
		if got != want {
			t.Errorf("Ingress annotation %q = %q, want %q", k, got, want)
		}
	}

	sec, ok := findDoc(docs, "Secret", "esc-agent")
	if !ok {
		t.Fatalf("missing Secret in helm template output:\n%s", out)
	}
	if got, _ := sec.StringData["token"].(string); got != wantToken {
		t.Errorf("Secret token = %q, want %q", got, wantToken)
	}
}

func TestValidateCABundleNormalizesPreamble(t *testing.T) {
	t.Parallel()

	cert1, _, err := generateCA("ca-one", time.Now().UTC())
	if err != nil {
		t.Fatalf("generateCA 1: %v", err)
	}
	cert2, _, err := generateCA("ca-two", time.Now().UTC())
	if err != nil {
		t.Fatalf("generateCA 2: %v", err)
	}

	dirty := "Certificate:\r\n  Subject: CN=stray-preamble\r\n\r\n" +
		strings.ReplaceAll(cert1, "\n", "\r\n") +
		"\r\n# intermediate comment\r\n" +
		strings.ReplaceAll(cert2, "\n", "\r\n") + "\r\n"

	art, err := RenderInstallArtifacts("ca-norm", InstallConfig{
		ControlPlaneURL: "https://cp.example.com",
		CABundle:        dirty,
		WorkspaceDomain: "ws.ca.example.com",
	}, "idkw_tok", "", "v0.5.0")
	if err != nil {
		t.Fatalf("RenderInstallArtifacts: %v", err)
	}

	want := cert1 + cert2
	if art.EffectiveConfig.CABundle != want {
		t.Errorf("normalized ca_bundle mismatch:\ngot:\n%s\nwant:\n%s", art.EffectiveConfig.CABundle, want)
	}
	for name, blob := range map[string]string{
		"effective_config": art.EffectiveConfig.CABundle,
		"values_yaml":      art.ValuesYAML,
		"manifest_yaml":    art.ManifestYAML,
	} {
		if strings.Contains(blob, "stray-preamble") || strings.Contains(blob, "intermediate comment") {
			t.Errorf("%s retained non-PEM preamble text:\n%s", name, blob)
		}
	}

	// Trailing garbage after a valid PEM block must still be rejected.
	_, err = RenderInstallArtifacts("ca-junk", InstallConfig{
		ControlPlaneURL: "https://cp.example.com",
		CABundle:        cert1 + "\ntrailing-garbage\n",
	}, "idkw_tok", "", "v0.5.0")
	var aerr *apierr.Error
	if !errors.As(err, &aerr) || aerr.Code != "invalid" {
		t.Fatalf("trailing garbage after PEM: got err=%v, want apierr invalid", err)
	}
}

func TestInstallConfigValidationRejectsHostileInput(t *testing.T) {
	t.Parallel()

	caCertPEM, _, err := generateCA("valid-ca", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	badHops := 99

	cases := []struct {
		name  string
		cfg   InstallConfig
		token string
	}{
		{name: "bad release namespace", cfg: InstallConfig{ReleaseNamespace: "BAD_NS; rm -rf /"}},
		{name: "bad workspace namespace", cfg: InstallConfig{WorkspaceNamespace: "../escape"}},
		{name: "bad ingress namespace", cfg: InstallConfig{IngressNamespace: "ns with space"}},
		{name: "too many replicas", cfg: InstallConfig{AgentReplicas: 99}},
		{name: "control plane url shell injection", cfg: InstallConfig{ControlPlaneURL: "https://cp.example.com$(id)"}},
		{name: "control plane url credentials", cfg: InstallConfig{ControlPlaneURL: "https://user:pass@cp.example.com"}},
		{name: "control plane url query", cfg: InstallConfig{ControlPlaneURL: "https://cp.example.com?foo=bar"}},
		{name: "ca_bundle private key rejected", cfg: InstallConfig{CABundle: "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n"}},
		{name: "ca_bundle garbage rejected", cfg: InstallConfig{CABundle: "not-a-pem-cert"}},
		{name: "both ca_bundle and existing_ca_secret", cfg: InstallConfig{CABundle: caCertPEM, ExistingCASecret: "ca-sec"}},
		{name: "image registry with scheme", cfg: InstallConfig{ImageRegistry: "https://registry.example.com"}},
		{name: "image registry shell metachar", cfg: InstallConfig{ImageRegistry: "reg.example.com;id"}},
		{name: "invalid exposure mode", cfg: InstallConfig{ExposureMode: "magic"}},
		{name: "invalid ingress preset", cfg: InstallConfig{IngressPreset: "haproxy"}},
		{name: "invalid ingress class", cfg: InstallConfig{IngressClass: "nginx --evil"}},
		{name: "invalid annotation key", cfg: InstallConfig{IngressAnnotations: map[string]string{"bad key!": "1"}}},
		{name: "control char in annotation value", cfg: InstallConfig{IngressAnnotations: map[string]string{"foo": "bar\nbaz"}}},
		{name: "trusted hops out of range", cfg: InstallConfig{TrustedHops: &badHops}},
		{name: "invalid workspace domain", cfg: InstallConfig{WorkspaceDomain: "evil.com/path"}},
		{name: "workspace domain IP rejected", cfg: InstallConfig{WorkspaceDomain: "192.168.1.1"}},
		{name: "invalid workspace scheme", cfg: InstallConfig{WorkspaceScheme: "ftp"}},
		{name: "invalid tls secret", cfg: InstallConfig{TLSSecret: "tls;id"}},
		{name: "invalid gateway_from CIDR", cfg: InstallConfig{GatewayFrom: []string{"not-a-cidr"}}},
		{name: "invalid existing_secret", cfg: InstallConfig{ExistingSecret: "BAD_SECRET"}},
		{name: "token with newline", cfg: InstallConfig{}, token: "idkw_abc\n--evil"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := RenderInstallArtifacts("good-worker", tc.cfg, tc.token, "", "v1.0.0")
			var aerr *apierr.Error
			if !errors.As(err, &aerr) || aerr.Code != "invalid" {
				t.Fatalf("case %q: got err=%v, want apierr invalid", tc.name, err)
			}
		})
	}
}

func setupWorkerInstallDB(t *testing.T) (*pgxpool.Pool, *Workers, *api.API) {
	t.Helper()
	if testing.Short() {
		t.Skip("extended test")
	}
	baseURL := cmp.Or(os.Getenv("IDEKUBE_TEST_DATABASE_URL"), "postgresql://idekube:idekube@127.0.0.1:5432/idekube_test")
	schemaName := "wk_install_test_" + strings.ReplaceAll(uuid.NewString()[:12], "-", "")
	admin, err := db.Open(t.Context(), baseURL)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	if err := admin.Ping(t.Context()); err != nil {
		admin.Close()
		t.Skipf("postgres unavailable: %v", err)
	}
	if _, err := admin.Exec(t.Context(), "CREATE SCHEMA "+schemaName); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schemaName+" CASCADE")
		admin.Close()
	})
	parsed, err := url.Parse(baseURL)
	if err != nil {
		t.Fatal(err)
	}
	q := parsed.Query()
	q.Set("search_path", schemaName)
	parsed.RawQuery = q.Encode()
	pool, err := db.Open(t.Context(), parsed.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	ctx := t.Context()
	st := settings.NewStore(pool, "")
	if err := st.Register(platform.Section); err != nil {
		t.Fatal(err)
	}
	ev := events.New(nil)
	aud := audit.New(ev)
	deps := &module.Deps{
		Pool:     pool,
		Settings: st,
		Events:   ev,
		Audit:    aud,
		Metrics:  prometheus.NewRegistry(),
	}
	wk := New(deps)
	m := wk.Module()
	for _, entry := range m.Settings {
		if err := st.Register(entry); err != nil {
			t.Fatal(err)
		}
	}
	if err := ev.Declare(m.Name, m.Actions, m.Events); err != nil {
		t.Fatal(err)
	}
	if err := coremigrations.Up(ctx, pool, coremigrations.Set{Name: m.Name, FS: m.Migrations}); err != nil {
		t.Fatalf("migrations.Up: %v", err)
	}
	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		_, err := st.Update(ctx, tx, platform.Section.Name(), settings.Doc{"external_url": "https://platform.example.com"})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	a := api.New(pool, st, apierr.NewErrors(), "test")
	adminPrincipal := authz.NewPrincipal(uuid.New(), "admin", []string{authz.SuperAdmin}, nil)
	a.Authenticate(func(context.Context, db.DBTX, string) (*authz.Principal, error) {
		return adminPrincipal, nil
	})
	wk.routes(a)
	return pool, wk, a
}

func doWorkerJSON(t *testing.T, handler http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequestWithContext(t.Context(), method, path, &buf)
	req.Header.Set("Authorization", "Bearer test-admin")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestWorkerInstallConfigRoundTripAndEndpoints(t *testing.T) {
	pool, _, a := setupWorkerInstallDB(t)

	// 1. Live preview before enrolling a worker.
	previewRec := doWorkerJSON(t, a.Mux, http.MethodPost, "/v1/workers/install/preview", map[string]any{
		"name": "gpu-east",
		"install_config": map[string]any{
			"exposure_mode":     "ingress",
			"ingress_preset":    "cluster_default",
			"ingress_namespace": "traefik",
			"workspace_domain":  "ws.east.example.com",
			"tls_secret":        "east-tls",
		},
	})
	if previewRec.Code != http.StatusOK {
		t.Fatalf("preview status = %d, body = %s", previewRec.Code, previewRec.Body.String())
	}
	var preview WorkerInstallArtifacts
	if err := json.Unmarshal(previewRec.Body.Bytes(), &preview); err != nil {
		t.Fatal(err)
	}
	if preview.EffectiveConfig.ControlPlaneURL != "https://platform.example.com" {
		t.Fatalf("preview did not inherit platform.external_url: %q", preview.EffectiveConfig.ControlPlaneURL)
	}
	if !strings.Contains(preview.HelmCommand, "'token=<YOUR_TOKEN>'") {
		t.Fatalf("preview helm_command should contain quoted placeholder token:\n%s", preview.HelmCommand)
	}

	// 2. POST /v1/workers persists install_config and returns artifacts with minted token.
	createRec := doWorkerJSON(t, a.Mux, http.MethodPost, "/v1/workers", map[string]any{
		"name":  "gpu-east",
		"title": "GPU East",
		"install_config": map[string]any{
			"release_namespace":   "idekube-east",
			"workspace_namespace": "east-ws",
			"agent_replicas":      3,
			"exposure_mode":       "ingress",
			"ingress_preset":      "traefik",
			"ingress_namespace":   "traefik-ns",
			"workspace_domain":    "ws.east.example.com",
			"tls_secret":          "east-tls",
		},
	})
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", createRec.Code, createRec.Body.String())
	}
	var created WorkerCreated
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(created.Token, TokenPrefix) {
		t.Fatalf("unexpected token: %q", created.Token)
	}
	if created.Worker.InstallConfig.ReleaseNamespace != "idekube-east" || created.Worker.InstallConfig.IngressPreset != "traefik" {
		t.Fatalf("created worker did not echo persisted install_config: %+v", created.Worker.InstallConfig)
	}
	if !strings.Contains(created.Artifacts.HelmCommand, created.Token) || !strings.Contains(created.Artifacts.ManifestYAML, created.Token) {
		t.Fatalf("created artifacts missing minted token")
	}

	workerID := created.Worker.ID.String()

	// 3. GET /v1/workers/{id} returns saved install_config.
	getRec := doWorkerJSON(t, a.Mux, http.MethodGet, "/v1/workers/"+workerID, nil)
	if getRec.Code != http.StatusOK {
		t.Fatalf("get status = %d, body = %s", getRec.Code, getRec.Body.String())
	}
	var fetched WorkerOut
	if err := json.Unmarshal(getRec.Body.Bytes(), &fetched); err != nil {
		t.Fatal(err)
	}
	if fetched.InstallConfig.WorkspaceDomain != "ws.east.example.com" || fetched.InstallConfig.AgentReplicas != 3 {
		t.Fatalf("GET install_config mismatch: %+v", fetched.InstallConfig)
	}

	// 4. PATCH /v1/workers/{id} updates both title and install_config.
	patchRec := doWorkerJSON(t, a.Mux, http.MethodPatch, "/v1/workers/"+workerID, map[string]any{
		"title": "GPU East Prod",
		"install_config": map[string]any{
			"exposure_mode":    "loadbalancer",
			"workspace_domain": "ws.lb.example.com",
			"tls_secret":       "lb-tls",
			"gateway_from":     []string{"10.0.0.0/8"},
		},
	})
	if patchRec.Code != http.StatusOK {
		t.Fatalf("patch status = %d, body = %s", patchRec.Code, patchRec.Body.String())
	}
	var patched WorkerOut
	if err := json.Unmarshal(patchRec.Body.Bytes(), &patched); err != nil {
		t.Fatal(err)
	}
	if patched.Title != "GPU East Prod" || patched.InstallConfig.ExposureMode != ExposureLoadBalancer || len(patched.InstallConfig.GatewayFrom) != 1 {
		t.Fatalf("PATCH result mismatch: %+v", patched)
	}

	// 5. POST /v1/workers/{id}/install renders saved config, and supports save:true + one-time token without leaking token to DB/audit.
	renderSavedRec := doWorkerJSON(t, a.Mux, http.MethodPost, "/v1/workers/"+workerID+"/install", map[string]any{})
	if renderSavedRec.Code != http.StatusOK {
		t.Fatalf("render saved status = %d, body = %s", renderSavedRec.Code, renderSavedRec.Body.String())
	}
	var savedArt WorkerInstallArtifacts
	if err := json.Unmarshal(renderSavedRec.Body.Bytes(), &savedArt); err != nil {
		t.Fatal(err)
	}
	if savedArt.EffectiveConfig.ExposureMode != ExposureLoadBalancer || !strings.Contains(savedArt.HelmCommand, "'token=<YOUR_TOKEN>'") {
		t.Fatalf("render saved mismatch: mode=%q helm=%s", savedArt.EffectiveConfig.ExposureMode, savedArt.HelmCommand)
	}

	ephemeralTok := "idkw_ephemeral_never_persisted"
	renderSaveRec := doWorkerJSON(t, a.Mux, http.MethodPost, "/v1/workers/"+workerID+"/install", map[string]any{
		"save":  true,
		"token": ephemeralTok,
		"install_config": map[string]any{
			"exposure_mode":    "nodeport",
			"workspace_domain": "ws.np.example.com",
			"workspace_scheme": "http",
		},
	})
	if renderSaveRec.Code != http.StatusOK {
		t.Fatalf("render save status = %d, body = %s", renderSaveRec.Code, renderSaveRec.Body.String())
	}
	var savedNew WorkerInstallArtifacts
	if err := json.Unmarshal(renderSaveRec.Body.Bytes(), &savedNew); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(savedNew.HelmCommand, ephemeralTok) || savedNew.EffectiveConfig.ExposureMode != ExposureNodePort {
		t.Fatalf("render save mismatch: %+v", savedNew)
	}
	// Verify DB saved nodeport config and NEVER persisted the ephemeral token in workers or audit_logs.
	var storedRaw string
	if err := pool.QueryRow(t.Context(), `SELECT install_config::text FROM workers WHERE id = $1`, created.Worker.ID).Scan(&storedRaw); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(storedRaw, `"nodeport"`) || strings.Contains(storedRaw, ephemeralTok) {
		t.Fatalf("unexpected stored install_config: %s", storedRaw)
	}
	var leaked int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_logs WHERE detail::text LIKE '%' || $1 || '%'`, ephemeralTok).Scan(&leaked); err != nil {
		t.Fatal(err)
	}
	if leaked != 0 {
		t.Fatalf("ephemeral token leaked into audit_logs (%d rows)", leaked)
	}

	// 6. POST /v1/workers/{id}/token rotates token and returns artifacts embedding the new token.
	rotRec := doWorkerJSON(t, a.Mux, http.MethodPost, "/v1/workers/"+workerID+"/token", nil)
	if rotRec.Code != http.StatusOK {
		t.Fatalf("rotate token status = %d, body = %s", rotRec.Code, rotRec.Body.String())
	}
	var rotated TokenOut
	if err := json.Unmarshal(rotRec.Body.Bytes(), &rotated); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(rotated.Token, TokenPrefix) || rotated.Token == created.Token {
		t.Fatalf("token did not rotate: %q", rotated.Token)
	}
	if !strings.Contains(rotated.Artifacts.HelmCommand, rotated.Token) || rotated.Artifacts.EffectiveConfig.ExposureMode != ExposureNodePort {
		t.Fatalf("rotated artifacts mismatch: mode=%q helm=%s", rotated.Artifacts.EffectiveConfig.ExposureMode, rotated.Artifacts.HelmCommand)
	}
}

func TestRenderInstallWorkspaceRoleGrantsPodDeleteWhilePeersRoleStaysReadOnly(t *testing.T) {
	t.Parallel()

	art, err := RenderInstallArtifacts("gpu-a", InstallConfig{}, "", "", "dev")
	if err != nil {
		t.Fatalf("RenderInstallArtifacts: %v", err)
	}
	docs := decodeManifestDocs(t, art.ManifestYAML)

	podVerbs := func(roleName string) []string {
		doc, ok := findDoc(docs, "Role", roleName)
		if !ok {
			t.Fatalf("Role %q not found in rendered manifest", roleName)
		}
		for _, rawRule := range doc.Rules {
			rule, _ := rawRule.(map[string]any)
			resources, _ := rule["resources"].([]any)
			if len(resources) == 1 && resources[0] == "pods" {
				verbsAny, _ := rule["verbs"].([]any)
				verbs := make([]string, 0, len(verbsAny))
				for _, v := range verbsAny {
					if s, ok := v.(string); ok {
						verbs = append(verbs, s)
					}
				}
				return verbs
			}
		}
		t.Fatalf("pods rule not found in Role %q", roleName)
		return nil
	}

	wsVerbs := podVerbs("gpu-a-agent")
	if !slices.Contains(wsVerbs, "delete") {
		t.Fatalf("workspace Role pods verbs = %v, want delete included for stop_timeout_s force-delete", wsVerbs)
	}
	peersVerbs := podVerbs("gpu-a-agent-peers")
	if slices.Contains(peersVerbs, "delete") || slices.Contains(peersVerbs, "patch") {
		t.Fatalf("peers Role pods verbs = %v, must stay read-only", peersVerbs)
	}
}
