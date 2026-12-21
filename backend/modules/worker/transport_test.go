package worker

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestBundledControlPlaneTLS(t *testing.T) {
	helm, err := exec.LookPath("helm")
	if err != nil {
		t.Skip("helm binary not installed")
	}
	chart := filepath.Join("..", "..", "..", "deploy", "helm", "idekube-platform")
	render := func(args ...string) []parsedManifestDoc {
		t.Helper()
		command := append([]string{"template", "demo", chart, "--namespace", "platform"}, args...)
		raw, err := exec.CommandContext(t.Context(), helm, command...).Output()
		if err != nil {
			t.Fatal(err)
		}
		return decodeManifestDocs(t, string(raw))
	}
	docs := render()
	doc := func(kind, name string) parsedManifestDoc {
		t.Helper()
		d, ok := findDoc(docs, kind, name)
		if !ok {
			t.Fatalf("missing %s %s", kind, name)
		}
		return d
	}
	const service = "demo-apiserver-tls"
	const hostname = service + ".platform.svc.cluster.local"
	certificate := doc("Secret", service)
	ca := doc("Secret", service+"-ca")
	if len(ca.Data) != 1 {
		t.Fatal("agent trust secret must contain only the CA")
	}
	key := func(d parsedManifestDoc, name string) []byte {
		t.Helper()
		raw, err := base64.StdEncoding.DecodeString(d.Data[name].(string))
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	pair, err := tls.X509KeyPair(key(certificate, "tls.crt"), key(certificate, "tls.key"))
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(key(ca, "ca.crt")) {
		t.Fatal("missing bundled trust anchor")
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := leaf.Verify(x509.VerifyOptions{DNSName: hostname, Roots: roots}); err != nil {
		t.Fatal(err)
	}
	agentSpec := func() string {
		raw, err := yaml.Marshal(doc("Deployment", "demo-agent").Spec)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	spec := agentSpec()
	if !strings.Contains(spec, "https://"+hostname+":8443") || !strings.Contains(spec, "secretName: "+service+"-ca") || strings.Contains(spec, "IDEKUBE_INSECURE") {
		t.Fatal("bundled agent lacks verified HTTPS")
	}
	ing := doc("Ingress", service)
	annotations := ing.Metadata["annotations"].(map[string]any)
	for name, want := range map[string]string{
		"backend-protocol": "HTTPS", "proxy-ssl-name": hostname,
		"proxy-ssl-secret": "platform/" + service + "-ca", "proxy-ssl-verify": "on", "proxy-ssl-server-name": "on",
	} {
		if got := annotations["nginx.ingress.kubernetes.io/"+name]; got != want {
			t.Fatalf("%s = %v, want %q", name, got, want)
		}
	}
	docs = render("--set", "global.controlPlaneTLS.enabled=false")
	spec = agentSpec()
	if !strings.Contains(spec, "http://demo-apiserver.platform.svc.cluster.local:8080") || !strings.Contains(spec, "IDEKUBE_INSECURE") {
		t.Fatal("explicit development mode did not enable plaintext")
	}
	if _, ok := findDoc(docs, "Ingress", service); ok {
		t.Fatal("worker TLS route present in plaintext mode")
	}
	docs = render("--set", "ingress.className=traefik", "--set", "global.controlPlaneTLS.existingSecret=pair", "--set", "global.controlPlaneTLS.existingCASecret=trust")
	if _, ok := findDoc(docs, "Ingress", service); ok {
		t.Fatal("nginx-only annotations rendered for another controller")
	}
	if _, ok := findDoc(docs, "Secret", service); ok || !strings.Contains(agentSpec(), "secretName: trust") {
		t.Fatal("operator-managed TLS secrets not used")
	}
}
