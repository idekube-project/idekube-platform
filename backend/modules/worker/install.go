package worker

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"maps"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v3"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/config"
	"github.com/idekube-project/idekube-platform/backend/core/platform"
)

const (
	ExposureIngress      = "ingress"
	ExposureLoadBalancer = "loadbalancer"
	ExposureNodePort     = "nodeport"
	ExposureClusterIP    = "clusterip"

	IngressPresetClusterDefault = "cluster_default"
	IngressPresetNginx          = "nginx"
	IngressPresetTraefik        = "traefik"
	IngressPresetContour        = "contour"
	IngressPresetALB            = "alb"
	IngressPresetCustom         = "custom"

	SchemeHTTPS = "https"
	SchemeHTTP  = "http"

	WarnControlPlaneUnset         = "control_plane_unset"
	WarnControlPlaneLocalhost     = "control_plane_localhost"
	WarnControlPlaneHTTP          = "control_plane_http"
	WarnDomainMissing             = "domain_missing"
	WarnTLSSecretMissing          = "tls_secret_missing"
	WarnIngressNamespaceMissing   = "ingress_namespace_missing"
	WarnCSPConnectSrcRequired     = "csp_connect_src_required"
	WarnGatewayUnreachableCluster = "gateway_unreachable_clusterip"
	WarnGatewayFromMissing        = "gateway_from_missing"
	WarnVersionUnpinned           = "version_unpinned"

	workerChartOCI    = "oci://ghcr.io/idekube-project/charts/idekube-worker"
	agentDefaultReg   = "ghcr.io"
	agentRepository   = "idekube-project/idekube-platform-agent"
	envoyDefaultReg   = "docker.io"
	envoyRepository   = "envoyproxy/envoy"
	envoyTag          = "distroless-v1.40.2"
	tokenPlaceholder  = "<YOUR_TOKEN>"
	urlPlaceholder    = "<CONTROL_PLANE_URL>"
	defaultReplicas   = 2
	maxReplicas       = 10
	agentMetricsPort  = 9091
	envoyMetricsPort  = 9902
	defaultMaxConns   = 50000
	defaultSidecarPsh = 48
)

var (
	k8sLabelRe      = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)
	k8sAnnotNameRe  = regexp.MustCompile(`^[A-Za-z0-9]([-A-Za-z0-9_.]{0,61}[A-Za-z0-9])?$`)
	imageRegistryRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*(?::[0-9]{1,5})?(?:/[A-Za-z0-9._-]+)*$`)
	releaseSemverRe = regexp.MustCompile(`^v?(\d+\.\d+\.\d+(?:-[0-9A-Za-z]+(?:\.[0-9A-Za-z]+)*)?)$`)
	gitDescribeRe   = regexp.MustCompile(`-g[0-9a-f]{7,}|-dirty$`)
	shellSafeRe     = regexp.MustCompile(`^[A-Za-z0-9._:/@=-]+$`)
)

// InstallConfig holds the non-secret deployment parameters persisted on a worker
// so operators can revisit, modify, and regenerate Helm commands, values.yaml,
// and kubectl manifests without rotating the worker token.
type InstallConfig struct {
	ReleaseNamespace     string            `json:"release_namespace,omitempty" required:"false" maxLength:"63" doc:"Kubernetes namespace where the worker agent and gateway run; defaults to idekube-<name>."`
	WorkspaceNamespace   string            `json:"workspace_namespace,omitempty" required:"false" maxLength:"63" doc:"Kubernetes namespace where workspace pods run; defaults to <name>-workspaces."`
	AgentReplicas        int               `json:"agent_replicas,omitempty" required:"false" minimum:"0" maximum:"10" doc:"Number of agent and gateway replicas (1-10; defaults to 2 when unset or 0)."`
	ControlPlaneURL      string            `json:"control_plane_url,omitempty" required:"false" maxLength:"512" doc:"Control plane URL the worker agents dial; defaults to platform.external_url."`
	ControlPlaneInsecure bool              `json:"control_plane_insecure,omitempty" required:"false" doc:"Allow plaintext http:// control plane connections (sends the worker token unencrypted)."`
	CABundle             string            `json:"ca_bundle,omitempty" required:"false" maxLength:"65536" doc:"Inline PEM CA certificate bundle to trust when connecting to the control plane."`
	ExistingCASecret     string            `json:"existing_ca_secret,omitempty" required:"false" maxLength:"253" doc:"Existing Secret in the release namespace holding ca.crt for the control plane CA bundle."`
	ImageRegistry        string            `json:"image_registry,omitempty" required:"false" maxLength:"253" doc:"Optional image registry override for air-gapped clusters (global.imageRegistry)."`
	ImagePullSecret      string            `json:"image_pull_secret,omitempty" required:"false" maxLength:"253" doc:"Optional imagePullSecrets name in the release namespace."`
	KubeletInsecureTLS   bool              `json:"kubelet_insecure_tls,omitempty" required:"false" doc:"Skip TLS verification when scraping kubelet :10250/stats/summary on clusters with self-signed kubelet certificates."`
	ExposureMode         string            `json:"exposure_mode,omitempty" required:"false" enum:"ingress,loadbalancer,nodeport,clusterip," doc:"How users reach the worker's Envoy workspace gateway; defaults to ingress."`
	IngressPreset        string            `json:"ingress_preset,omitempty" required:"false" enum:"cluster_default,nginx,traefik,contour,alb,custom," doc:"Ingress controller preset when exposure_mode is ingress; defaults to cluster_default."`
	IngressClass         string            `json:"ingress_class,omitempty" required:"false" maxLength:"253" doc:"Kubernetes IngressClass name; empty omits spec.ingressClassName so the cluster default applies."`
	IngressNamespace     string            `json:"ingress_namespace,omitempty" required:"false" maxLength:"63" doc:"Namespace of the ingress controller for NetworkPolicy; empty permits any non-workspace namespace."`
	IngressAnnotations   map[string]string `json:"ingress_annotations,omitempty" required:"false" doc:"Annotations applied to the workspace gateway Ingress resource."`
	TrustedHops          *int              `json:"trusted_hops,omitempty" required:"false" nullable:"true" minimum:"0" maximum:"10" doc:"Number of reverse proxies in front of Envoy appending to X-Forwarded-For; null uses mode default (1 for ingress, 0 otherwise)."`
	WorkspaceDomain      string            `json:"workspace_domain,omitempty" required:"false" maxLength:"253" doc:"Wildcard DNS domain serving workspaces at <id>.<domain>."`
	WorkspaceScheme      string            `json:"workspace_scheme,omitempty" required:"false" enum:"https,http," doc:"URL scheme for workspace links; defaults to https."`
	TLSSecret            string            `json:"tls_secret,omitempty" required:"false" maxLength:"253" doc:"TLS Secret name in the release namespace holding the wildcard certificate for *.<workspace_domain>."`
	NetworkPolicyEnabled *bool             `json:"network_policy_enabled,omitempty" required:"false" nullable:"true" doc:"Whether to deploy the worker NetworkPolicy; defaults to true when unset."`
	GatewayFrom          []string          `json:"gateway_from,omitempty" required:"false" maxItems:"32" doc:"Allowed source CIDRs (ipBlock) for NetworkPolicy ingress to the Envoy gateway port."`
	ExistingSecret       string            `json:"existing_secret,omitempty" required:"false" maxLength:"253" doc:"Existing Secret name in the release namespace holding the worker token under key 'token'."`
}

// WorkerInstallArtifacts is the authoritative backend-rendered deployment output
// for a worker: Helm command, values.yaml, standalone kubectl YAML, warnings,
// and resolved effective configuration.
type WorkerInstallArtifacts struct {
	HelmCommand     string        `json:"helm_command" doc:"Multiline helm upgrade --install command tailored to effective_config."`
	ValuesYAML      string        `json:"values_yaml" doc:"Complete Helm values.yaml matching the idekube-worker chart structure."`
	ManifestYAML    string        `json:"manifest_yaml" doc:"Standalone multi-document Kubernetes YAML aligned with the idekube-worker chart templates."`
	Warnings        []string      `json:"warnings" enum:"control_plane_unset,control_plane_localhost,control_plane_http,domain_missing,tls_secret_missing,ingress_namespace_missing,csp_connect_src_required,gateway_unreachable_clusterip,gateway_from_missing,version_unpinned" doc:"Typed advisory warning codes for the rendered configuration."`
	EffectiveConfig InstallConfig `json:"effective_config" doc:"Resolved deployment configuration with all defaults applied."`
}

// InstallConfigOf unmarshals a worker's persisted install_config jsonb column.
func InstallConfigOf(raw json.RawMessage) (InstallConfig, error) {
	var cfg InstallConfig
	if len(raw) == 0 || string(raw) == "null" {
		return cfg, nil
	}
	err := json.Unmarshal(raw, &cfg)
	return cfg, err
}

// installConfigForRow loads a worker's saved install_config, falling back to
// its live agent-reported domain/scheme when install_config has never been saved.
func installConfigForRow(raw json.RawMessage, liveDomain, liveScheme string) (InstallConfig, error) {
	cfg, err := InstallConfigOf(raw)
	if err != nil {
		return cfg, err
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "{}" || string(trimmed) == "null" {
		if cfg.WorkspaceDomain == "" && liveDomain != "" {
			cfg.WorkspaceDomain = liveDomain
		}
		if cfg.WorkspaceScheme == "" && liveScheme != "" {
			cfg.WorkspaceScheme = liveScheme
		}
	}
	return cfg, nil
}

func validateK8sLabel(field, value string) error {
	if value == "" {
		return nil
	}
	if !k8sLabelRe.MatchString(value) {
		return apierr.Invalid("install_config.%s: must be a valid Kubernetes DNS label (lower-case letters, digits and dashes, 1-63 chars)", field)
	}
	return nil
}

func validateK8sSubdomain(field, value string) error {
	if value == "" {
		return nil
	}
	if len(value) > 253 {
		return apierr.Invalid("install_config.%s: must not exceed 253 characters", field)
	}
	for label := range strings.SplitSeq(value, ".") {
		if !k8sLabelRe.MatchString(label) {
			return apierr.Invalid("install_config.%s: must be a valid Kubernetes DNS subdomain", field)
		}
	}
	return nil
}

func validateControlPlaneURL(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	if strings.ContainsAny(raw, " \t\r\n\"'\\()<>") {
		return "", apierr.Invalid("install_config.control_plane_url: must be a valid http:// or https:// URL without whitespace or unsafe characters")
	}
	for _, r := range raw {
		if unicode.IsControl(r) {
			return "", apierr.Invalid("install_config.control_plane_url: must not contain control characters")
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || (u.Scheme != SchemeHTTP && u.Scheme != SchemeHTTPS) || u.Hostname() == "" {
		return "", apierr.Invalid("install_config.control_plane_url: must be a valid http:// or https:// URL with a host")
	}
	if u.User != nil {
		return "", apierr.Invalid("install_config.control_plane_url: must not contain credentials")
	}
	if u.ForceQuery || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(raw, "?#") {
		return "", apierr.Invalid("install_config.control_plane_url: must not contain a query string or fragment")
	}
	return strings.TrimRight(raw, "/"), nil
}

func validateCABundle(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	if len(raw) > 65536 {
		return "", apierr.Invalid("install_config.ca_bundle: exceeds 64 KiB limit")
	}
	if strings.ContainsRune(raw, '\x00') {
		return "", apierr.Invalid("install_config.ca_bundle: must not contain NUL bytes")
	}
	rest := []byte(strings.ReplaceAll(raw, "\r\n", "\n"))
	var out bytes.Buffer
	blocks := 0
	for len(rest) > 0 {
		var blk *pem.Block
		blk, rest = pem.Decode(rest)
		if blk == nil {
			if len(bytes.TrimSpace(rest)) > 0 {
				return "", apierr.Invalid("install_config.ca_bundle: must contain only valid PEM CERTIFICATE blocks")
			}
			break
		}
		if blk.Type != "CERTIFICATE" {
			return "", apierr.Invalid("install_config.ca_bundle: unexpected PEM block %q (only CERTIFICATE is allowed)", blk.Type)
		}
		if err := pem.Encode(&out, &pem.Block{Type: blk.Type, Bytes: blk.Bytes}); err != nil {
			return "", apierr.Invalid("install_config.ca_bundle: failed to encode PEM block")
		}
		blocks++
	}
	if blocks == 0 {
		return "", apierr.Invalid("install_config.ca_bundle: must contain at least one PEM CERTIFICATE block")
	}
	return out.String(), nil
}

func validateAnnotationKey(key string) error {
	if key == "" || len(key) > 316 {
		return apierr.Invalid("install_config.ingress_annotations: annotation key %q is invalid", key)
	}
	prefix, name, hasPrefix := strings.Cut(key, "/")
	if hasPrefix {
		if err := validateK8sSubdomain("ingress_annotations", prefix); err != nil {
			return apierr.Invalid("install_config.ingress_annotations: key prefix %q is not a valid DNS subdomain", prefix)
		}
		if !k8sAnnotNameRe.MatchString(name) {
			return apierr.Invalid("install_config.ingress_annotations: key name %q is invalid", name)
		}
		return nil
	}
	if !k8sAnnotNameRe.MatchString(key) {
		return apierr.Invalid("install_config.ingress_annotations: key %q is invalid", key)
	}
	return nil
}

func validateInstallToken(token string) error {
	if len(token) > 256 {
		return apierr.Invalid("token: must not exceed 256 characters")
	}
	for _, r := range token {
		if unicode.IsControl(r) {
			return apierr.Invalid("token: must not contain control characters")
		}
	}
	return nil
}

// ValidateAndNormalize validates every field of InstallConfig and returns a
// trimmed, canonical copy suitable for persistence and rendering.
func (c InstallConfig) ValidateAndNormalize() (InstallConfig, error) {
	out := c
	out.ReleaseNamespace = strings.TrimSpace(c.ReleaseNamespace)
	out.WorkspaceNamespace = strings.TrimSpace(c.WorkspaceNamespace)
	out.ControlPlaneURL = strings.TrimSpace(c.ControlPlaneURL)
	out.ExistingCASecret = strings.TrimSpace(c.ExistingCASecret)
	out.ImageRegistry = strings.TrimRight(strings.TrimSpace(c.ImageRegistry), "/")
	out.ImagePullSecret = strings.TrimSpace(c.ImagePullSecret)
	out.ExposureMode = strings.TrimSpace(c.ExposureMode)
	out.IngressPreset = strings.TrimSpace(c.IngressPreset)
	out.IngressClass = strings.TrimSpace(c.IngressClass)
	out.IngressNamespace = strings.TrimSpace(c.IngressNamespace)
	out.WorkspaceDomain = strings.ToLower(strings.TrimSpace(c.WorkspaceDomain))
	out.WorkspaceScheme = strings.TrimSpace(c.WorkspaceScheme)
	out.TLSSecret = strings.TrimSpace(c.TLSSecret)
	out.ExistingSecret = strings.TrimSpace(c.ExistingSecret)

	if err := validateK8sLabel("release_namespace", out.ReleaseNamespace); err != nil {
		return out, err
	}
	if err := validateK8sLabel("workspace_namespace", out.WorkspaceNamespace); err != nil {
		return out, err
	}
	if err := validateK8sLabel("ingress_namespace", out.IngressNamespace); err != nil {
		return out, err
	}
	if out.AgentReplicas < 0 || out.AgentReplicas > maxReplicas {
		return out, apierr.Invalid("install_config.agent_replicas: must be between 1 and %d", maxReplicas)
	}
	var err error
	if out.ControlPlaneURL, err = validateControlPlaneURL(out.ControlPlaneURL); err != nil {
		return out, err
	}
	if out.CABundle, err = validateCABundle(c.CABundle); err != nil {
		return out, err
	}
	if err := validateK8sSubdomain("existing_ca_secret", out.ExistingCASecret); err != nil {
		return out, err
	}
	if out.CABundle != "" && out.ExistingCASecret != "" {
		return out, apierr.Invalid("install_config: specify either ca_bundle or existing_ca_secret, not both")
	}
	if out.ImageRegistry != "" {
		if strings.Contains(out.ImageRegistry, "..") || !imageRegistryRe.MatchString(out.ImageRegistry) {
			return out, apierr.Invalid("install_config.image_registry: must be a registry host[:port][/path] without scheme or whitespace")
		}
	}
	if err := validateK8sSubdomain("image_pull_secret", out.ImagePullSecret); err != nil {
		return out, err
	}
	switch out.ExposureMode {
	case "", ExposureIngress, ExposureLoadBalancer, ExposureNodePort, ExposureClusterIP:
	default:
		return out, apierr.Invalid("install_config.exposure_mode: must be one of ingress, loadbalancer, nodeport, clusterip")
	}
	switch out.IngressPreset {
	case "", IngressPresetClusterDefault, IngressPresetNginx, IngressPresetTraefik, IngressPresetContour, IngressPresetALB, IngressPresetCustom:
	default:
		return out, apierr.Invalid("install_config.ingress_preset: must be one of cluster_default, nginx, traefik, contour, alb, custom")
	}
	if err := validateK8sSubdomain("ingress_class", out.IngressClass); err != nil {
		return out, err
	}
	if len(c.IngressAnnotations) > 32 {
		return out, apierr.Invalid("install_config.ingress_annotations: at most 32 annotations are allowed")
	}
	if len(c.IngressAnnotations) > 0 {
		cleaned := make(map[string]string, len(c.IngressAnnotations))
		for k, v := range c.IngressAnnotations {
			k = strings.TrimSpace(k)
			if err := validateAnnotationKey(k); err != nil {
				return out, err
			}
			if len(v) > 1024 {
				return out, apierr.Invalid("install_config.ingress_annotations.%s: value exceeds 1024 characters", k)
			}
			for _, r := range v {
				if unicode.IsControl(r) {
					return out, apierr.Invalid("install_config.ingress_annotations.%s: value must not contain control characters", k)
				}
			}
			cleaned[k] = v
		}
		out.IngressAnnotations = cleaned
	} else {
		out.IngressAnnotations = nil
	}
	if c.TrustedHops != nil {
		if *c.TrustedHops < 0 || *c.TrustedHops > 10 {
			return out, apierr.Invalid("install_config.trusted_hops: must be between 0 and 10")
		}
		hops := *c.TrustedHops
		out.TrustedHops = &hops
	}
	if err := validateWorkerDomain(out.WorkspaceDomain); err != nil {
		return out, apierr.Invalid("install_config.workspace_domain: %v", err)
	}
	switch out.WorkspaceScheme {
	case "", SchemeHTTPS, SchemeHTTP:
	default:
		return out, apierr.Invalid("install_config.workspace_scheme: must be https or http")
	}
	if err := validateK8sSubdomain("tls_secret", out.TLSSecret); err != nil {
		return out, err
	}
	if c.NetworkPolicyEnabled != nil {
		v := *c.NetworkPolicyEnabled
		out.NetworkPolicyEnabled = &v
	}
	if len(c.GatewayFrom) > 32 {
		return out, apierr.Invalid("install_config.gateway_from: at most 32 CIDRs are allowed")
	}
	if len(c.GatewayFrom) > 0 {
		cidrs := make([]string, 0, len(c.GatewayFrom))
		for _, entry := range c.GatewayFrom {
			entry = strings.TrimSpace(entry)
			if entry == "" {
				continue
			}
			pfx, err := netip.ParsePrefix(entry)
			if err != nil {
				return out, apierr.Invalid("install_config.gateway_from: %q is not a valid CIDR (e.g. 10.0.0.0/8)", entry)
			}
			cidrs = append(cidrs, pfx.String())
		}
		if len(cidrs) > 0 {
			out.GatewayFrom = cidrs
		} else {
			out.GatewayFrom = nil
		}
	} else {
		out.GatewayFrom = nil
	}
	if err := validateK8sSubdomain("existing_secret", out.ExistingSecret); err != nil {
		return out, err
	}
	return out, nil
}

func defaultNginxIngressAnnotations() map[string]string {
	return map[string]string{
		"nginx.ingress.kubernetes.io/proxy-body-size":    "0",
		"nginx.ingress.kubernetes.io/proxy-read-timeout": "3600",
		"nginx.ingress.kubernetes.io/proxy-send-timeout": "3600",
	}
}

func clampK8sName(s string, maxLen int) string {
	if len(s) > maxLen {
		s = s[:maxLen]
	}
	return strings.TrimRight(s, "-")
}

func workerFullname(name string) string {
	return clampK8sName(name, 40) + "-agent"
}

func defaultReleaseNamespace(name string) string {
	return clampK8sName("idekube-"+name, 63)
}

func defaultWorkspaceNamespace(name string) string {
	return clampK8sName(name+"-workspaces", 63)
}

// resolveInstallConfig applies authoritative defaults without mutating cfg.
func resolveInstallConfig(workerName string, cfg InstallConfig, platformExternalURL string) InstallConfig {
	name := cmp.Or(strings.TrimSpace(workerName), "worker")
	eff := cfg
	if eff.ReleaseNamespace == "" {
		eff.ReleaseNamespace = defaultReleaseNamespace(name)
	}
	if eff.WorkspaceNamespace == "" {
		eff.WorkspaceNamespace = defaultWorkspaceNamespace(name)
	}
	if eff.AgentReplicas <= 0 {
		eff.AgentReplicas = defaultReplicas
	}
	if eff.ControlPlaneURL == "" {
		eff.ControlPlaneURL = strings.TrimRight(strings.TrimSpace(platformExternalURL), "/")
	}
	if strings.HasPrefix(eff.ControlPlaneURL, "http://") {
		eff.ControlPlaneInsecure = true
	}
	if eff.ExposureMode == "" {
		eff.ExposureMode = ExposureIngress
	}
	if eff.ExposureMode == ExposureIngress {
		if eff.IngressPreset == "" {
			eff.IngressPreset = IngressPresetClusterDefault
		}
		if eff.IngressClass == "" {
			switch eff.IngressPreset {
			case IngressPresetNginx:
				eff.IngressClass = "nginx"
			case IngressPresetTraefik:
				eff.IngressClass = "traefik"
			case IngressPresetContour:
				eff.IngressClass = "contour"
			case IngressPresetALB:
				eff.IngressClass = "alb"
			}
		}
		if len(eff.IngressAnnotations) > 0 {
			eff.IngressAnnotations = maps.Clone(eff.IngressAnnotations)
		} else if eff.IngressPreset == IngressPresetNginx {
			eff.IngressAnnotations = defaultNginxIngressAnnotations()
		}
	} else {
		eff.IngressPreset = ""
		eff.IngressClass = ""
		eff.IngressNamespace = ""
		eff.IngressAnnotations = nil
	}
	if eff.TrustedHops == nil {
		hops := 0
		if eff.ExposureMode == ExposureIngress {
			hops = 1
		}
		eff.TrustedHops = &hops
	} else {
		hops := *eff.TrustedHops
		eff.TrustedHops = &hops
	}
	if eff.WorkspaceScheme == "" {
		eff.WorkspaceScheme = SchemeHTTPS
	}
	if eff.NetworkPolicyEnabled == nil {
		enabled := true
		eff.NetworkPolicyEnabled = &enabled
	} else {
		enabled := *eff.NetworkPolicyEnabled
		eff.NetworkPolicyEnabled = &enabled
	}
	if len(eff.GatewayFrom) > 0 {
		eff.GatewayFrom = slices.Clone(eff.GatewayFrom)
	}
	return eff
}

func releaseSemver(version string) (chartVer, imageTag string, pinned bool) {
	v := strings.TrimSpace(version)
	if v == "" || v == "dev" || gitDescribeRe.MatchString(v) {
		return "", "latest", false
	}
	m := releaseSemverRe.FindStringSubmatch(v)
	if len(m) != 2 {
		return "", "latest", false
	}
	return m[1], v, true
}

func isLocalhostURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "localhost" || strings.HasSuffix(h, ".localhost") || h == "127.0.0.1" || h == "::1" || h == "0.0.0.0"
}

func computeInstallWarnings(workerName string, eff InstallConfig, pinned bool) []string {
	warnings := []string{}
	if eff.ControlPlaneURL == "" {
		warnings = append(warnings, WarnControlPlaneUnset)
	} else {
		if isLocalhostURL(eff.ControlPlaneURL) {
			warnings = append(warnings, WarnControlPlaneLocalhost)
		}
		if strings.HasPrefix(eff.ControlPlaneURL, "http://") || eff.ControlPlaneInsecure {
			warnings = append(warnings, WarnControlPlaneHTTP)
		}
	}
	if eff.WorkspaceDomain == "" {
		warnings = append(warnings, WarnDomainMissing)
	} else if workerName != Local {
		warnings = append(warnings, WarnCSPConnectSrcRequired)
	}
	if eff.WorkspaceScheme == SchemeHTTPS && eff.TLSSecret == "" {
		warnings = append(warnings, WarnTLSSecretMissing)
	}
	npEnabled := eff.NetworkPolicyEnabled == nil || *eff.NetworkPolicyEnabled
	if eff.ExposureMode == ExposureIngress && npEnabled && eff.IngressNamespace == "" {
		warnings = append(warnings, WarnIngressNamespaceMissing)
	}
	if eff.ExposureMode == ExposureClusterIP {
		warnings = append(warnings, WarnGatewayUnreachableCluster)
	}
	if eff.ExposureMode != ExposureIngress && npEnabled && len(eff.GatewayFrom) == 0 {
		warnings = append(warnings, WarnGatewayFromMissing)
	}
	if !pinned {
		warnings = append(warnings, WarnVersionUnpinned)
	}
	return warnings
}

func shellArg(s string) string {
	if s != "" && shellSafeRe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func escapeHelmKey(k string) string {
	r := strings.NewReplacer(`\`, `\\`, `.`, `\.`, `,`, `\,`, `[`, `\[`, `]`, `\]`)
	return r.Replace(k)
}

func escapeHelmVal(v string) string {
	r := strings.NewReplacer(`\`, `\\`, `,`, `\,`, `{`, `\{`, `}`, `\}`)
	return r.Replace(v)
}

func gatewayServiceType(mode string) string {
	switch mode {
	case ExposureLoadBalancer:
		return "LoadBalancer"
	case ExposureNodePort:
		return "NodePort"
	default:
		return "ClusterIP"
	}
}

func renderHelmCommand(name string, rawCfg, eff InstallConfig, token, chartVer string, pinned bool) string {
	lines := []string{
		fmt.Sprintf("helm upgrade --install %s %s", shellArg(name), workerChartOCI),
	}
	if pinned {
		lines = append(lines, "  --version "+shellArg(chartVer))
	}
	lines = append(lines, fmt.Sprintf("  --namespace %s --create-namespace", shellArg(eff.ReleaseNamespace)))

	cpURL := cmp.Or(eff.ControlPlaneURL, urlPlaceholder)
	lines = append(lines, "  --set "+shellArg("controlPlane.url="+escapeHelmVal(cpURL)))
	if eff.ControlPlaneInsecure {
		lines = append(lines, "  --set controlPlane.insecure=true")
	}
	if eff.ExistingCASecret != "" {
		lines = append(lines, "  --set "+shellArg("controlPlane.existingCASecret="+escapeHelmVal(eff.ExistingCASecret)))
	} else if eff.CABundle != "" {
		lines = append(lines, "  --set-file controlPlane.caBundle=ca.crt")
	}

	if eff.ExistingSecret != "" {
		lines = append(lines, "  --set "+shellArg("existingSecret="+escapeHelmVal(eff.ExistingSecret)))
	} else {
		tok := cmp.Or(token, tokenPlaceholder)
		lines = append(lines, "  --set-string "+shellArg("token="+escapeHelmVal(tok)))
	}

	if eff.WorkspaceNamespace != defaultWorkspaceNamespace(name) {
		lines = append(lines, "  --set "+shellArg("workspaces.namespace="+escapeHelmVal(eff.WorkspaceNamespace)))
	}
	if eff.WorkspaceDomain != "" {
		lines = append(lines, "  --set "+shellArg("workspaces.domain="+escapeHelmVal(eff.WorkspaceDomain)))
	}
	if eff.WorkspaceScheme != SchemeHTTPS {
		lines = append(lines, "  --set "+shellArg("workspaces.scheme="+eff.WorkspaceScheme))
	}
	if eff.TLSSecret != "" {
		lines = append(lines, "  --set "+shellArg("workspaces.tlsSecret="+escapeHelmVal(eff.TLSSecret)))
	}

	if eff.AgentReplicas != defaultReplicas {
		lines = append(lines, fmt.Sprintf("  --set agent.replicas=%d", eff.AgentReplicas))
	}
	if eff.KubeletInsecureTLS {
		lines = append(lines, "  --set agent.kubeletInsecureTLS=true")
	}
	if eff.ImageRegistry != "" {
		lines = append(lines, "  --set "+shellArg("global.imageRegistry="+escapeHelmVal(eff.ImageRegistry)))
	}
	if eff.ImagePullSecret != "" {
		lines = append(lines, "  --set "+shellArg("global.imagePullSecrets[0]="+escapeHelmVal(eff.ImagePullSecret)))
	}

	switch eff.ExposureMode {
	case ExposureIngress:
		lines = append(lines, "  --set gateway.ingress.enabled=true")
		if eff.IngressClass != "" {
			lines = append(lines, "  --set "+shellArg("gateway.ingress.className="+escapeHelmVal(eff.IngressClass)))
		}
		for _, k := range slices.Sorted(maps.Keys(eff.IngressAnnotations)) {
			arg := fmt.Sprintf("gateway.ingress.annotations.%s=%s", escapeHelmKey(k), escapeHelmVal(eff.IngressAnnotations[k]))
			lines = append(lines, "  --set-string "+shellArg(arg))
		}
	case ExposureLoadBalancer, ExposureNodePort:
		lines = append(lines, "  --set gateway.service.type="+gatewayServiceType(eff.ExposureMode))
	}

	if rawCfg.TrustedHops != nil && eff.TrustedHops != nil {
		lines = append(lines, fmt.Sprintf("  --set gateway.trustedHops=%d", *eff.TrustedHops))
	}

	if eff.NetworkPolicyEnabled != nil && !*eff.NetworkPolicyEnabled {
		lines = append(lines, "  --set networkPolicy.enabled=false")
	} else {
		if eff.ExposureMode == ExposureIngress && eff.IngressNamespace != "" {
			lines = append(lines, "  --set "+shellArg("networkPolicy.ingressNamespace="+escapeHelmVal(eff.IngressNamespace)))
		}
		for i, cidr := range eff.GatewayFrom {
			lines = append(lines, "  --set "+shellArg(fmt.Sprintf("networkPolicy.gatewayFrom[%d].ipBlock.cidr=%s", i, cidr)))
		}
	}

	return strings.Join(lines, " \\\n")
}

// Helm values.yaml structs strictly matching charts/idekube-worker/values.yaml.
type helmValuesDoc struct {
	Global        *helmGlobalValues       `yaml:"global,omitempty"`
	ControlPlane  helmControlPlaneValues  `yaml:"controlPlane"`
	Token         string                  `yaml:"token,omitempty"`
	ExistingSec   string                  `yaml:"existingSecret,omitempty"`
	Workspaces    helmWorkspacesValues    `yaml:"workspaces"`
	Gateway       helmGatewayValues       `yaml:"gateway"`
	Agent         helmAgentValues         `yaml:"agent"`
	NetworkPolicy helmNetworkPolicyValues `yaml:"networkPolicy"`
}

type helmGlobalValues struct {
	ImageRegistry    string   `yaml:"imageRegistry,omitempty"`
	ImagePullSecrets []string `yaml:"imagePullSecrets,omitempty"`
}

type helmControlPlaneValues struct {
	URL              string `yaml:"url"`
	CABundle         string `yaml:"caBundle,omitempty"`
	ExistingCASecret string `yaml:"existingCASecret,omitempty"`
	Insecure         bool   `yaml:"insecure,omitempty"`
}

type helmWorkspacesValues struct {
	Namespace string `yaml:"namespace"`
	Domain    string `yaml:"domain"`
	Scheme    string `yaml:"scheme"`
	TLSSecret string `yaml:"tlsSecret,omitempty"`
}

type helmGatewayValues struct {
	Service     helmGatewayServiceValues `yaml:"service"`
	Ingress     helmGatewayIngressValues `yaml:"ingress"`
	TrustedHops *int                     `yaml:"trustedHops,omitempty"`
}

type helmGatewayServiceValues struct {
	Type string `yaml:"type"`
}

type helmGatewayIngressValues struct {
	Enabled     bool              `yaml:"enabled"`
	ClassName   string            `yaml:"className,omitempty"`
	Annotations map[string]string `yaml:"annotations,omitempty"`
}

type helmAgentValues struct {
	Replicas           int  `yaml:"replicas"`
	KubeletInsecureTLS bool `yaml:"kubeletInsecureTLS,omitempty"`
}

type helmNetworkPolicyValues struct {
	Enabled          bool               `yaml:"enabled"`
	IngressNamespace string             `yaml:"ingressNamespace,omitempty"`
	GatewayFrom      []helmNetPolIPPeer `yaml:"gatewayFrom,omitempty"`
}

type helmNetPolIPPeer struct {
	IPBlock helmIPBlock `yaml:"ipBlock"`
}

type helmIPBlock struct {
	CIDR string `yaml:"cidr"`
}

func encodeYAML(docs ...any) (string, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	for _, doc := range docs {
		if err := enc.Encode(doc); err != nil {
			_ = enc.Close()
			return "", err
		}
	}
	if err := enc.Close(); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func renderValuesYAML(rawCfg, eff InstallConfig, token string) (string, error) {
	doc := helmValuesDoc{
		ControlPlane: helmControlPlaneValues{
			URL:              cmp.Or(eff.ControlPlaneURL, urlPlaceholder),
			CABundle:         eff.CABundle,
			ExistingCASecret: eff.ExistingCASecret,
			Insecure:         eff.ControlPlaneInsecure,
		},
		Workspaces: helmWorkspacesValues{
			Namespace: eff.WorkspaceNamespace,
			Domain:    eff.WorkspaceDomain,
			Scheme:    eff.WorkspaceScheme,
			TLSSecret: eff.TLSSecret,
		},
		Gateway: helmGatewayValues{
			Service: helmGatewayServiceValues{Type: gatewayServiceType(eff.ExposureMode)},
			Ingress: helmGatewayIngressValues{
				Enabled:     eff.ExposureMode == ExposureIngress,
				ClassName:   eff.IngressClass,
				Annotations: eff.IngressAnnotations,
			},
		},
		Agent: helmAgentValues{
			Replicas:           eff.AgentReplicas,
			KubeletInsecureTLS: eff.KubeletInsecureTLS,
		},
		NetworkPolicy: helmNetworkPolicyValues{
			Enabled:          eff.NetworkPolicyEnabled == nil || *eff.NetworkPolicyEnabled,
			IngressNamespace: eff.IngressNamespace,
		},
	}
	if eff.ImageRegistry != "" || eff.ImagePullSecret != "" {
		g := &helmGlobalValues{ImageRegistry: eff.ImageRegistry}
		if eff.ImagePullSecret != "" {
			g.ImagePullSecrets = []string{eff.ImagePullSecret}
		}
		doc.Global = g
	}
	if eff.ExistingSecret != "" {
		doc.ExistingSec = eff.ExistingSecret
	} else {
		doc.Token = cmp.Or(token, tokenPlaceholder)
	}
	if rawCfg.TrustedHops != nil && eff.TrustedHops != nil {
		hops := *eff.TrustedHops
		doc.Gateway.TrustedHops = &hops
	}
	for _, cidr := range eff.GatewayFrom {
		doc.NetworkPolicy.GatewayFrom = append(doc.NetworkPolicy.GatewayFrom, helmNetPolIPPeer{
			IPBlock: helmIPBlock{CIDR: cidr},
		})
	}
	return encodeYAML(doc)
}

func renderEnvoyYAML(directTLS bool, trustedHops int) string {
	gatewayPort := 8080
	if directTLS {
		gatewayPort = 8443
	}
	var b strings.Builder
	fmt.Fprintf(&b, `node: {id: gateway, cluster: idekube}
admin:
  address: {socket_address: {address: 127.0.0.1, port_value: 9901}}
overload_manager:
  resource_monitors:
    - name: envoy.resource_monitors.global_downstream_max_connections
      typed_config:
        "@type": type.googleapis.com/envoy.extensions.resource_monitors.downstream_connections.v3.DownstreamConnectionsConfig
        max_active_downstream_connections: %d
stats_config:
  stats_matcher:
    inclusion_list:
      patterns:
        - safe_regex: {regex: '^cluster\.(ws|side)-[^.]+\.upstream_cx_((rx|tx)_bytes_total|active)$'}
        - prefix: "server."
        - prefix: "http.gateway."
        - prefix: "cluster.agent."
dynamic_resources:
  ads_config:
    api_type: DELTA_GRPC
    transport_api_version: V3
    grpc_services: [{envoy_grpc: {cluster_name: agent}}]
  cds_config: {ads: {}, resource_api_version: V3}
static_resources:
  clusters:
    - name: agent
      type: STATIC
      connect_timeout: 1s
      typed_extension_protocol_options:
        envoy.extensions.upstreams.http.v3.HttpProtocolOptions:
          "@type": type.googleapis.com/envoy.extensions.upstreams.http.v3.HttpProtocolOptions
          explicit_http_config: {http2_protocol_options: {}}
      load_assignment:
        cluster_name: agent
        endpoints: [{lb_endpoints: [{endpoint: {address: {socket_address: {address: 127.0.0.1, port_value: 18000}}}}]}]
    - name: envoy_admin
      type: STATIC
      connect_timeout: 1s
      load_assignment:
        cluster_name: envoy_admin
        endpoints: [{lb_endpoints: [{endpoint: {address: {socket_address: {address: 127.0.0.1, port_value: 9901}}}}]}]
  listeners:
    - name: http
      address: {socket_address: {address: 0.0.0.0, port_value: %d}}
      filter_chains:
        - filters:
            - name: envoy.filters.network.http_connection_manager
              typed_config:
                "@type": type.googleapis.com/envoy.extensions.filters.network.http_connection_manager.v3.HttpConnectionManager
                stat_prefix: gateway
                use_remote_address: true
                xff_num_trusted_hops: %d
                normalize_path: true
                merge_slashes: true
                path_with_escaped_slashes_action: UNESCAPE_AND_REDIRECT
                stream_idle_timeout: 3600s
                request_timeout: 0s
                upgrade_configs: [{upgrade_type: websocket}]
                rds:
                  route_config_name: workspaces
                  config_source: {ads: {}, resource_api_version: V3}
                http_filters:
                  - name: envoy.filters.http.cors
                    typed_config: {"@type": type.googleapis.com/envoy.extensions.filters.http.cors.v3.Cors}
                  - name: envoy.filters.http.ext_authz
                    typed_config:
                      "@type": type.googleapis.com/envoy.extensions.filters.http.ext_authz.v3.ExtAuthz
                      transport_api_version: V3
                      failure_mode_allow: false
                      grpc_service: {envoy_grpc: {cluster_name: agent}, timeout: 15s}
                  - name: envoy.filters.http.router
                    typed_config: {"@type": type.googleapis.com/envoy.extensions.filters.http.router.v3.Router}
`, defaultMaxConns, gatewayPort, trustedHops)
	if directTLS {
		b.WriteString(`          transport_socket:
            name: envoy.transport_sockets.tls
            typed_config:
              "@type": type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.DownstreamTlsContext
              common_tls_context:
                tls_certificates:
                  - certificate_chain: {filename: /etc/envoy/tls/tls.crt}
                    private_key: {filename: /etc/envoy/tls/tls.key}
                    watched_directory: {path: /etc/envoy/tls}
`)
	}
	fmt.Fprintf(&b, `    - name: envoy_metrics
      address: {socket_address: {address: 0.0.0.0, port_value: %d}}
      filter_chains:
        - filters:
            - name: envoy.filters.network.http_connection_manager
              typed_config:
                "@type": type.googleapis.com/envoy.extensions.filters.network.http_connection_manager.v3.HttpConnectionManager
                stat_prefix: envoy_metrics
                normalize_path: true
                merge_slashes: true
                route_config:
                  name: envoy_metrics
                  virtual_hosts:
                    - name: envoy_metrics
                      domains: ["*"]
                      routes:
                        - match:
                            path: /stats/prometheus
                            headers:
                              - name: ":method"
                                string_match: {exact: GET}
                          route:
                            cluster: envoy_admin
                        - match: {prefix: /}
                          direct_response: {status: 404}
                http_filters:
                  - name: envoy.filters.http.router
                    typed_config: {"@type": type.googleapis.com/envoy.extensions.filters.http.router.v3.Router}
`, envoyMetricsPort)
	return b.String()
}

// Minimal typed Kubernetes manifest structs (avoiding k8s.io/api imports outside
// backend/worker/ per depguard, while keeping deterministic YAML field order).
type k8sMeta struct {
	Name        string            `yaml:"name"`
	Namespace   string            `yaml:"namespace,omitempty"`
	Labels      map[string]string `yaml:"labels,omitempty"`
	Annotations map[string]string `yaml:"annotations,omitempty"`
}

type k8sNamespace struct {
	APIVersion string  `yaml:"apiVersion"`
	Kind       string  `yaml:"kind"`
	Metadata   k8sMeta `yaml:"metadata"`
}

type k8sServiceAccount struct {
	APIVersion string  `yaml:"apiVersion"`
	Kind       string  `yaml:"kind"`
	Metadata   k8sMeta `yaml:"metadata"`
}

type k8sSecret struct {
	APIVersion string            `yaml:"apiVersion"`
	Kind       string            `yaml:"kind"`
	Metadata   k8sMeta           `yaml:"metadata"`
	StringData map[string]string `yaml:"stringData"`
}

type k8sConfigMap struct {
	APIVersion string            `yaml:"apiVersion"`
	Kind       string            `yaml:"kind"`
	Metadata   k8sMeta           `yaml:"metadata"`
	Data       map[string]string `yaml:"data,omitempty"`
}

type k8sPolicyRule struct {
	APIGroups     []string `yaml:"apiGroups"`
	Resources     []string `yaml:"resources"`
	ResourceNames []string `yaml:"resourceNames,omitempty"`
	Verbs         []string `yaml:"verbs"`
}

type k8sRole struct {
	APIVersion string          `yaml:"apiVersion"`
	Kind       string          `yaml:"kind"`
	Metadata   k8sMeta         `yaml:"metadata"`
	Rules      []k8sPolicyRule `yaml:"rules"`
}

type k8sRoleRef struct {
	APIGroup string `yaml:"apiGroup"`
	Kind     string `yaml:"kind"`
	Name     string `yaml:"name"`
}

type k8sSubject struct {
	Kind      string `yaml:"kind"`
	Name      string `yaml:"name"`
	Namespace string `yaml:"namespace"`
}

type k8sRoleBinding struct {
	APIVersion string       `yaml:"apiVersion"`
	Kind       string       `yaml:"kind"`
	Metadata   k8sMeta      `yaml:"metadata"`
	RoleRef    k8sRoleRef   `yaml:"roleRef"`
	Subjects   []k8sSubject `yaml:"subjects"`
}

type k8sServicePort struct {
	Name       string `yaml:"name"`
	Port       int    `yaml:"port"`
	TargetPort string `yaml:"targetPort"`
}

type k8sService struct {
	APIVersion string         `yaml:"apiVersion"`
	Kind       string         `yaml:"kind"`
	Metadata   k8sMeta        `yaml:"metadata"`
	Spec       k8sServiceSpec `yaml:"spec"`
}

type k8sServiceSpec struct {
	Type                     string            `yaml:"type,omitempty"`
	ClusterIP                string            `yaml:"clusterIP,omitempty"`
	PublishNotReadyAddresses bool              `yaml:"publishNotReadyAddresses,omitempty"`
	Selector                 map[string]string `yaml:"selector"`
	Ports                    []k8sServicePort  `yaml:"ports"`
}

type k8sLabelSelector struct {
	MatchLabels      map[string]string           `yaml:"matchLabels,omitempty"`
	MatchExpressions []k8sLabelSelectorMatchExpr `yaml:"matchExpressions,omitempty"`
}

type k8sLabelSelectorMatchExpr struct {
	Key      string   `yaml:"key"`
	Operator string   `yaml:"operator"`
	Values   []string `yaml:"values"`
}

type k8sDeployment struct {
	APIVersion string            `yaml:"apiVersion"`
	Kind       string            `yaml:"kind"`
	Metadata   k8sMeta           `yaml:"metadata"`
	Spec       k8sDeploymentSpec `yaml:"spec"`
}

type k8sDeploymentSpec struct {
	Replicas                int                `yaml:"replicas"`
	ProgressDeadlineSeconds int                `yaml:"progressDeadlineSeconds"`
	Strategy                k8sDeployStrategy  `yaml:"strategy"`
	Selector                k8sLabelSelector   `yaml:"selector"`
	Template                k8sPodTemplateSpec `yaml:"template"`
}

type k8sDeployStrategy struct {
	Type          string           `yaml:"type"`
	RollingUpdate k8sRollingUpdate `yaml:"rollingUpdate"`
}

type k8sRollingUpdate struct {
	MaxUnavailable int `yaml:"maxUnavailable"`
	MaxSurge       int `yaml:"maxSurge"`
}

type k8sPodTemplateSpec struct {
	Metadata k8sPodMeta `yaml:"metadata"`
	Spec     k8sPodSpec `yaml:"spec"`
}

type k8sPodMeta struct {
	Labels      map[string]string `yaml:"labels"`
	Annotations map[string]string `yaml:"annotations,omitempty"`
}

type k8sPodSpec struct {
	ServiceAccountName            string                `yaml:"serviceAccountName"`
	TerminationGracePeriodSeconds int                   `yaml:"terminationGracePeriodSeconds"`
	Affinity                      *k8sAffinity          `yaml:"affinity,omitempty"`
	AutomountServiceAccountToken  bool                  `yaml:"automountServiceAccountToken"`
	ImagePullSecrets              []k8sLocalObjectRef   `yaml:"imagePullSecrets,omitempty"`
	SecurityContext               k8sPodSecurityContext `yaml:"securityContext"`
	Containers                    []k8sContainer        `yaml:"containers"`
	Volumes                       []k8sVolume           `yaml:"volumes"`
}

type k8sLocalObjectRef struct {
	Name string `yaml:"name"`
}

type k8sAffinity struct {
	PodAntiAffinity k8sPodAntiAffinity `yaml:"podAntiAffinity"`
}

type k8sPodAntiAffinity struct {
	PreferredDuringSchedulingIgnoredDuringExecution []k8sWeightedPodAffinity `yaml:"preferredDuringSchedulingIgnoredDuringExecution"`
}

type k8sWeightedPodAffinity struct {
	Weight          int                `yaml:"weight"`
	PodAffinityTerm k8sPodAffinityTerm `yaml:"podAffinityTerm"`
}

type k8sPodAffinityTerm struct {
	TopologyKey   string           `yaml:"topologyKey"`
	LabelSelector k8sLabelSelector `yaml:"labelSelector"`
}

type k8sPodSecurityContext struct {
	RunAsNonRoot   bool               `yaml:"runAsNonRoot"`
	RunAsUser      int                `yaml:"runAsUser"`
	SeccompProfile *k8sSeccompProfile `yaml:"seccompProfile,omitempty"`
}

type k8sSeccompProfile struct {
	Type string `yaml:"type"`
}

type k8sContainer struct {
	Name            string                 `yaml:"name"`
	Image           string                 `yaml:"image"`
	ImagePullPolicy string                 `yaml:"imagePullPolicy"`
	Args            []string               `yaml:"args,omitempty"`
	Env             []k8sEnvVar            `yaml:"env,omitempty"`
	Lifecycle       *k8sLifecycle          `yaml:"lifecycle,omitempty"`
	Ports           []k8sContainerPort     `yaml:"ports"`
	StartupProbe    *k8sProbe              `yaml:"startupProbe,omitempty"`
	LivenessProbe   *k8sProbe              `yaml:"livenessProbe,omitempty"`
	ReadinessProbe  *k8sProbe              `yaml:"readinessProbe,omitempty"`
	Resources       k8sResources           `yaml:"resources"`
	SecurityContext k8sContainerSecContext `yaml:"securityContext"`
	VolumeMounts    []k8sVolumeMount       `yaml:"volumeMounts"`
}

type k8sEnvVar struct {
	Name      string        `yaml:"name"`
	Value     string        `yaml:"value,omitempty"`
	ValueFrom *k8sEnvSource `yaml:"valueFrom,omitempty"`
}

type k8sEnvSource struct {
	FieldRef k8sFieldRef `yaml:"fieldRef"`
}

type k8sFieldRef struct {
	FieldPath string `yaml:"fieldPath"`
}

type k8sLifecycle struct {
	PreStop k8sLifecycleHandler `yaml:"preStop"`
}

type k8sLifecycleHandler struct {
	Sleep k8sSleepAction `yaml:"sleep"`
}

type k8sSleepAction struct {
	Seconds int `yaml:"seconds"`
}

type k8sContainerPort struct {
	Name          string `yaml:"name"`
	ContainerPort int    `yaml:"containerPort"`
}

type k8sProbe struct {
	HTTPGet          *k8sHTTPGetAction   `yaml:"httpGet,omitempty"`
	TCPSocket        *k8sTCPSocketAction `yaml:"tcpSocket,omitempty"`
	PeriodSeconds    int                 `yaml:"periodSeconds,omitempty"`
	TimeoutSeconds   int                 `yaml:"timeoutSeconds,omitempty"`
	FailureThreshold int                 `yaml:"failureThreshold,omitempty"`
}

type k8sHTTPGetAction struct {
	Path string `yaml:"path"`
	Port string `yaml:"port"`
}

type k8sTCPSocketAction struct {
	Port string `yaml:"port"`
}

type k8sResources struct {
	Requests map[string]string `yaml:"requests"`
	Limits   map[string]string `yaml:"limits"`
}

type k8sContainerSecContext struct {
	AllowPrivilegeEscalation bool            `yaml:"allowPrivilegeEscalation"`
	ReadOnlyRootFilesystem   bool            `yaml:"readOnlyRootFilesystem"`
	Capabilities             k8sCapabilities `yaml:"capabilities"`
}

type k8sCapabilities struct {
	Drop []string `yaml:"drop"`
}

type k8sVolumeMount struct {
	Name      string `yaml:"name"`
	MountPath string `yaml:"mountPath"`
	ReadOnly  bool   `yaml:"readOnly"`
}

type k8sVolume struct {
	Name      string                 `yaml:"name"`
	Secret    *k8sSecretVolumeSource `yaml:"secret,omitempty"`
	ConfigMap *k8sConfigMapVolSource `yaml:"configMap,omitempty"`
	Projected *k8sProjectedVolSource `yaml:"projected,omitempty"`
}

type k8sKeyToPath struct {
	Key  string `yaml:"key"`
	Path string `yaml:"path"`
}

type k8sSecretVolumeSource struct {
	SecretName string         `yaml:"secretName"`
	Items      []k8sKeyToPath `yaml:"items,omitempty"`
}

type k8sConfigMapVolSource struct {
	Name string `yaml:"name"`
}

type k8sProjectedVolSource struct {
	Sources []k8sVolumeProjection `yaml:"sources"`
}

type k8sVolumeProjection struct {
	ServiceAccountToken *k8sSATokenProjection    `yaml:"serviceAccountToken,omitempty"`
	ConfigMap           *k8sConfigMapProjection  `yaml:"configMap,omitempty"`
	DownwardAPI         *k8sDownwardAPIProjector `yaml:"downwardAPI,omitempty"`
}

type k8sSATokenProjection struct {
	Path              string `yaml:"path"`
	ExpirationSeconds int    `yaml:"expirationSeconds"`
}

type k8sConfigMapProjection struct {
	Name  string         `yaml:"name"`
	Items []k8sKeyToPath `yaml:"items"`
}

type k8sDownwardAPIProjector struct {
	Items []k8sDownwardAPIFile `yaml:"items"`
}

type k8sDownwardAPIFile struct {
	Path     string      `yaml:"path"`
	FieldRef k8sFieldRef `yaml:"fieldRef"`
}

type k8sPDB struct {
	APIVersion string     `yaml:"apiVersion"`
	Kind       string     `yaml:"kind"`
	Metadata   k8sMeta    `yaml:"metadata"`
	Spec       k8sPDBSpec `yaml:"spec"`
}

type k8sPDBSpec struct {
	MinAvailable int              `yaml:"minAvailable"`
	Selector     k8sLabelSelector `yaml:"selector"`
}

type k8sIngress struct {
	APIVersion string         `yaml:"apiVersion"`
	Kind       string         `yaml:"kind"`
	Metadata   k8sMeta        `yaml:"metadata"`
	Spec       k8sIngressSpec `yaml:"spec"`
}

type k8sIngressSpec struct {
	IngressClassName string           `yaml:"ingressClassName,omitempty"`
	TLS              []k8sIngressTLS  `yaml:"tls,omitempty"`
	Rules            []k8sIngressRule `yaml:"rules"`
}

type k8sIngressTLS struct {
	Hosts      []string `yaml:"hosts"`
	SecretName string   `yaml:"secretName"`
}

type k8sIngressRule struct {
	Host string             `yaml:"host"`
	HTTP k8sHTTPIngressRule `yaml:"http"`
}

type k8sHTTPIngressRule struct {
	Paths []k8sHTTPIngressPath `yaml:"paths"`
}

type k8sHTTPIngressPath struct {
	Path     string            `yaml:"path"`
	PathType string            `yaml:"pathType"`
	Backend  k8sIngressBackend `yaml:"backend"`
}

type k8sIngressBackend struct {
	Service k8sIngressService `yaml:"service"`
}

type k8sIngressService struct {
	Name string                `yaml:"name"`
	Port k8sIngressServicePort `yaml:"port"`
}

type k8sIngressServicePort struct {
	Name string `yaml:"name"`
}

type k8sNetworkPolicy struct {
	APIVersion string               `yaml:"apiVersion"`
	Kind       string               `yaml:"kind"`
	Metadata   k8sMeta              `yaml:"metadata"`
	Spec       k8sNetworkPolicySpec `yaml:"spec"`
}

type k8sNetworkPolicySpec struct {
	PodSelector k8sLabelSelector      `yaml:"podSelector"`
	PolicyTypes []string              `yaml:"policyTypes"`
	Ingress     []k8sNetPolIngressRow `yaml:"ingress"`
}

type k8sNetPolIngressRow struct {
	Ports []k8sNetPolPort `yaml:"ports"`
	From  []k8sNetPolPeer `yaml:"from"`
}

type k8sNetPolPort struct {
	Port string `yaml:"port"`
}

type k8sNetPolPeer struct {
	NamespaceSelector *k8sLabelSelector `yaml:"namespaceSelector,omitempty"`
	PodSelector       *k8sLabelSelector `yaml:"podSelector,omitempty"`
	IPBlock           *helmIPBlock      `yaml:"ipBlock,omitempty"`
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func renderManifestYAML(name string, eff InstallConfig, token, imageTag string) (string, error) {
	fullname := workerFullname(name)
	agentNs := eff.ReleaseNamespace
	wsNs := eff.WorkspaceNamespace
	clusterRoleName := fullname + "-" + agentNs
	directTLS := eff.ExposureMode != ExposureIngress && eff.TLSSecret != ""
	hasCA := eff.CABundle != "" || eff.ExistingCASecret != ""
	trustedHops := 0
	if eff.TrustedHops != nil {
		trustedHops = *eff.TrustedHops
	}

	labels := map[string]string{
		"app.kubernetes.io/name":       "idekube-worker",
		"app.kubernetes.io/instance":   name,
		"app.kubernetes.io/version":    imageTag,
		"app.kubernetes.io/managed-by": "kubectl",
	}
	agentLabels := maps.Clone(labels)
	agentLabels["app.kubernetes.io/component"] = "agent"
	headlessLabels := maps.Clone(agentLabels)
	headlessLabels["idekube.io/service"] = "headless"

	selector := map[string]string{
		"app.kubernetes.io/name":      "idekube-worker",
		"app.kubernetes.io/instance":  name,
		"app.kubernetes.io/component": "agent",
	}
	agentLabelsEnv := fmt.Sprintf("app.kubernetes.io/name=idekube-worker,app.kubernetes.io/instance=%s,app.kubernetes.io/component=agent", name)

	envoyYAML := renderEnvoyYAML(directTLS, trustedHops)
	gatewayPort := 8080
	if directTLS {
		gatewayPort = 8443
	}

	agentReg := cmp.Or(eff.ImageRegistry, agentDefaultReg)
	envoyReg := cmp.Or(eff.ImageRegistry, envoyDefaultReg)
	agentImage := fmt.Sprintf("%s/%s:%s", agentReg, agentRepository, imageTag)
	envoyImage := fmt.Sprintf("%s/%s:%s", envoyReg, envoyRepository, envoyTag)

	var docs []any
	docs = append(docs, k8sNamespace{
		APIVersion: "v1", Kind: "Namespace",
		Metadata: k8sMeta{Name: agentNs, Labels: labels},
	})
	if wsNs != agentNs {
		docs = append(docs, k8sNamespace{
			APIVersion: "v1", Kind: "Namespace",
			Metadata: k8sMeta{Name: wsNs, Labels: labels},
		})
	}
	docs = append(docs, k8sServiceAccount{
		APIVersion: "v1", Kind: "ServiceAccount",
		Metadata: k8sMeta{Name: fullname, Namespace: agentNs, Labels: labels},
	})
	if eff.ExistingSecret == "" {
		docs = append(docs, k8sSecret{
			APIVersion: "v1", Kind: "Secret",
			Metadata:   k8sMeta{Name: fullname, Namespace: agentNs, Labels: labels},
			StringData: map[string]string{"token": cmp.Or(token, tokenPlaceholder)},
		})
	}
	if eff.CABundle != "" && eff.ExistingCASecret == "" {
		docs = append(docs, k8sConfigMap{
			APIVersion: "v1", Kind: "ConfigMap",
			Metadata: k8sMeta{Name: fullname + "-ca", Namespace: agentNs, Labels: labels},
			Data:     map[string]string{"ca.crt": eff.CABundle},
		})
	}
	docs = append(docs,
		k8sConfigMap{
			APIVersion: "v1", Kind: "ConfigMap",
			Metadata: k8sMeta{Name: fullname + "-memory", Namespace: agentNs, Labels: labels},
		},
		k8sRole{
			APIVersion: "rbac.authorization.k8s.io/v1", Kind: "Role",
			Metadata: k8sMeta{Name: fullname + "-memory", Namespace: agentNs, Labels: labels},
			Rules: []k8sPolicyRule{
				{APIGroups: []string{""}, Resources: []string{"configmaps"}, ResourceNames: []string{fullname + "-memory"}, Verbs: []string{"get", "patch"}},
				{APIGroups: []string{"coordination.k8s.io"}, Resources: []string{"leases"}, Verbs: []string{"create"}},
				{APIGroups: []string{"coordination.k8s.io"}, Resources: []string{"leases"}, ResourceNames: []string{fullname + "-leader"}, Verbs: []string{"get", "update"}},
				{APIGroups: []string{"apps"}, Resources: []string{"deployments"}, ResourceNames: []string{fullname}, Verbs: []string{"get", "patch"}},
			},
		},
		k8sRoleBinding{
			APIVersion: "rbac.authorization.k8s.io/v1", Kind: "RoleBinding",
			Metadata: k8sMeta{Name: fullname + "-memory", Namespace: agentNs, Labels: labels},
			RoleRef:  k8sRoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "Role", Name: fullname + "-memory"},
			Subjects: []k8sSubject{{Kind: "ServiceAccount", Name: fullname, Namespace: agentNs}},
		},
		k8sRole{
			APIVersion: "rbac.authorization.k8s.io/v1", Kind: "Role",
			Metadata: k8sMeta{Name: fullname, Namespace: wsNs, Labels: labels},
			Rules: []k8sPolicyRule{
				{APIGroups: []string{"apps"}, Resources: []string{"statefulsets"}, Verbs: []string{"get", "list", "watch", "create", "patch", "delete"}},
				{APIGroups: []string{"apps"}, Resources: []string{"deployments"}, Verbs: []string{"get", "list", "watch", "create", "patch", "delete"}},
				{APIGroups: []string{""}, Resources: []string{"persistentvolumeclaims"}, Verbs: []string{"get", "list", "watch", "create", "patch", "delete"}},
				{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get", "list", "watch", "patch", "delete"}},
				{APIGroups: []string{""}, Resources: []string{"services"}, Verbs: []string{"get", "create", "patch"}},
				{APIGroups: []string{""}, Resources: []string{"secrets"}, Verbs: []string{"get", "list", "watch", "create", "update", "patch", "delete"}},
				{APIGroups: []string{"networking.k8s.io"}, Resources: []string{"networkpolicies"}, Verbs: []string{"get", "list", "watch", "create", "patch", "delete"}},
				{APIGroups: []string{"batch"}, Resources: []string{"jobs"}, Verbs: []string{"get", "create", "patch", "delete"}},
			},
		},
		k8sRoleBinding{
			APIVersion: "rbac.authorization.k8s.io/v1", Kind: "RoleBinding",
			Metadata: k8sMeta{Name: fullname, Namespace: wsNs, Labels: labels},
			RoleRef:  k8sRoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "Role", Name: fullname},
			Subjects: []k8sSubject{{Kind: "ServiceAccount", Name: fullname, Namespace: agentNs}},
		},
		// Read-only watch of agent pods in the release namespace for Rendezvous sharding.
		k8sRole{
			APIVersion: "rbac.authorization.k8s.io/v1", Kind: "Role",
			Metadata: k8sMeta{Name: fullname + "-peers", Namespace: agentNs, Labels: labels},
			Rules: []k8sPolicyRule{
				{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get", "list", "watch"}},
			},
		},
		k8sRoleBinding{
			APIVersion: "rbac.authorization.k8s.io/v1", Kind: "RoleBinding",
			Metadata: k8sMeta{Name: fullname + "-peers", Namespace: agentNs, Labels: labels},
			RoleRef:  k8sRoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "Role", Name: fullname + "-peers"},
			Subjects: []k8sSubject{{Kind: "ServiceAccount", Name: fullname, Namespace: agentNs}},
		},
		// Least-privilege ClusterRole: nodes/stats and nodes/metrics only, never nodes/proxy.
		k8sRole{
			APIVersion: "rbac.authorization.k8s.io/v1", Kind: "ClusterRole",
			Metadata: k8sMeta{Name: clusterRoleName, Labels: labels},
			Rules: []k8sPolicyRule{
				{APIGroups: []string{""}, Resources: []string{"nodes"}, Verbs: []string{"get", "list", "watch"}},
				{APIGroups: []string{"storage.k8s.io"}, Resources: []string{"storageclasses"}, Verbs: []string{"get", "list", "watch"}},
				{APIGroups: []string{"node.k8s.io"}, Resources: []string{"runtimeclasses"}, Verbs: []string{"get", "list", "watch"}},
				{APIGroups: []string{""}, Resources: []string{"nodes/stats", "nodes/metrics"}, Verbs: []string{"get"}},
			},
		},
		k8sRoleBinding{
			APIVersion: "rbac.authorization.k8s.io/v1", Kind: "ClusterRoleBinding",
			Metadata: k8sMeta{Name: clusterRoleName, Labels: labels},
			RoleRef:  k8sRoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "ClusterRole", Name: clusterRoleName},
			Subjects: []k8sSubject{{Kind: "ServiceAccount", Name: fullname, Namespace: agentNs}},
		},
		k8sConfigMap{
			APIVersion: "v1", Kind: "ConfigMap",
			Metadata: k8sMeta{Name: fullname + "-gateway", Namespace: agentNs, Labels: labels},
			Data:     map[string]string{"envoy.yaml": envoyYAML},
		},
		k8sService{
			APIVersion: "v1", Kind: "Service",
			Metadata: k8sMeta{Name: fullname, Namespace: agentNs, Labels: agentLabels},
			Spec: k8sServiceSpec{
				Selector: selector,
				Ports:    []k8sServicePort{{Name: "http", Port: 8081, TargetPort: "http"}},
			},
		},
		k8sService{
			APIVersion: "v1", Kind: "Service",
			Metadata: k8sMeta{Name: fullname + "-headless", Namespace: agentNs, Labels: headlessLabels},
			Spec: k8sServiceSpec{
				ClusterIP:                "None",
				PublishNotReadyAddresses: true,
				Selector:                 selector,
				Ports: []k8sServicePort{
					{Name: "metrics", Port: agentMetricsPort, TargetPort: "metrics"},
					{Name: "envoy-metrics", Port: envoyMetricsPort, TargetPort: "envoy-metrics"},
				},
			},
		},
	)

	gwSvcPort := k8sServicePort{Name: "http", Port: 80, TargetPort: "gateway"}
	if directTLS {
		gwSvcPort = k8sServicePort{Name: "https", Port: 443, TargetPort: "gateway"}
	}
	docs = append(docs, k8sService{
		APIVersion: "v1", Kind: "Service",
		Metadata: k8sMeta{Name: fullname + "-gateway", Namespace: agentNs, Labels: labels},
		Spec: k8sServiceSpec{
			Type:     gatewayServiceType(eff.ExposureMode),
			Selector: selector,
			Ports:    []k8sServicePort{gwSvcPort},
		},
	})

	env := []k8sEnvVar{
		{Name: "IDEKUBE_CONTROL_PLANE_URL", Value: cmp.Or(eff.ControlPlaneURL, urlPlaceholder)},
		{Name: "IDEKUBE_WORKER_TOKEN_FILE", Value: "/etc/idekube/token/token"},
	}
	if eff.ControlPlaneInsecure {
		env = append(env, k8sEnvVar{Name: "IDEKUBE_INSECURE", Value: "true"})
	}
	env = append(env,
		k8sEnvVar{Name: "IDEKUBE_INSTANCE", ValueFrom: &k8sEnvSource{FieldRef: k8sFieldRef{FieldPath: "metadata.uid"}}},
		k8sEnvVar{Name: "IDEKUBE_MEMORY", Value: fullname + "-memory"},
		k8sEnvVar{Name: "IDEKUBE_LEASE", Value: fullname + "-leader"},
		k8sEnvVar{Name: "IDEKUBE_PEERS", Value: fmt.Sprintf("%s-headless.%s.svc.cluster.local:%d", fullname, agentNs, agentMetricsPort)},
		k8sEnvVar{Name: "IDEKUBE_METRICS_LISTEN", Value: fmt.Sprintf(":%d", agentMetricsPort)},
		k8sEnvVar{Name: "IDEKUBE_USAGE", Value: "true"},
	)
	if eff.KubeletInsecureTLS {
		env = append(env, k8sEnvVar{Name: "IDEKUBE_KUBELET_INSECURE_TLS", Value: "true"})
	}
	env = append(env,
		k8sEnvVar{Name: "IDEKUBE_SIDECAR_PUSHERS", Value: strconv.Itoa(defaultSidecarPsh)},
		k8sEnvVar{Name: "IDEKUBE_DEPLOYMENT", Value: fullname},
		k8sEnvVar{Name: "IDEKUBE_NAMESPACE", Value: wsNs},
		k8sEnvVar{Name: "IDEKUBE_DOMAIN", Value: eff.WorkspaceDomain},
		k8sEnvVar{Name: "IDEKUBE_SCHEME", Value: eff.WorkspaceScheme},
		k8sEnvVar{Name: "IDEKUBE_SIDECAR_URL", Value: fmt.Sprintf("http://%s.%s.svc.cluster.local:8081", fullname, agentNs)},
		k8sEnvVar{Name: "IDEKUBE_AGENT_NAMESPACE", Value: agentNs},
		k8sEnvVar{Name: "IDEKUBE_AGENT_LABELS", Value: agentLabelsEnv},
		k8sEnvVar{Name: "IDEKUBE_TRUSTED_HOPS", Value: strconv.Itoa(trustedHops)},
		k8sEnvVar{Name: "IDEKUBE_LOG_LEVEL", Value: "INFO"},
		k8sEnvVar{Name: "IDEKUBE_LOG_JSON", Value: "true"},
	)
	if hasCA {
		env = append(env, k8sEnvVar{Name: "IDEKUBE_CA_FILE", Value: "/etc/idekube/ca/ca.crt"})
	}

	agentMounts := []k8sVolumeMount{
		{Name: "kube-api-access", MountPath: "/var/run/secrets/kubernetes.io/serviceaccount", ReadOnly: true},
		{Name: "token", MountPath: "/etc/idekube/token", ReadOnly: true},
	}
	if hasCA {
		agentMounts = append(agentMounts, k8sVolumeMount{Name: "ca", MountPath: "/etc/idekube/ca", ReadOnly: true})
	}
	gatewayMounts := []k8sVolumeMount{
		{Name: "gateway", MountPath: "/etc/envoy", ReadOnly: true},
	}
	if directTLS {
		gatewayMounts = append(gatewayMounts, k8sVolumeMount{Name: "tls", MountPath: "/etc/envoy/tls", ReadOnly: true})
	}

	tokenSecretName := cmp.Or(eff.ExistingSecret, fullname)
	volumes := []k8sVolume{
		{
			Name: "token",
			Secret: &k8sSecretVolumeSource{
				SecretName: tokenSecretName,
				Items:      []k8sKeyToPath{{Key: "token", Path: "token"}},
			},
		},
		{
			Name: "kube-api-access",
			Projected: &k8sProjectedVolSource{
				Sources: []k8sVolumeProjection{
					{ServiceAccountToken: &k8sSATokenProjection{Path: "token", ExpirationSeconds: 3607}},
					{ConfigMap: &k8sConfigMapProjection{Name: "kube-root-ca.crt", Items: []k8sKeyToPath{{Key: "ca.crt", Path: "ca.crt"}}}},
					{DownwardAPI: &k8sDownwardAPIProjector{Items: []k8sDownwardAPIFile{{Path: "namespace", FieldRef: k8sFieldRef{FieldPath: "metadata.namespace"}}}}},
				},
			},
		},
		{
			Name:      "gateway",
			ConfigMap: &k8sConfigMapVolSource{Name: fullname + "-gateway"},
		},
	}
	if directTLS {
		volumes = append(volumes, k8sVolume{
			Name:   "tls",
			Secret: &k8sSecretVolumeSource{SecretName: eff.TLSSecret},
		})
	}
	if eff.ExistingCASecret != "" {
		volumes = append(volumes, k8sVolume{
			Name: "ca",
			Secret: &k8sSecretVolumeSource{
				SecretName: eff.ExistingCASecret,
				Items:      []k8sKeyToPath{{Key: "ca.crt", Path: "ca.crt"}},
			},
		})
	} else if eff.CABundle != "" {
		volumes = append(volumes, k8sVolume{
			Name:      "ca",
			ConfigMap: &k8sConfigMapVolSource{Name: fullname + "-ca"},
		})
	}

	podAnnotations := map[string]string{
		"checksum/gateway":            sha256Hex(envoyYAML),
		"prometheus.io/scrape":        "true",
		"prometheus.io/port":          strconv.Itoa(agentMetricsPort),
		"prometheus.io/path":          "/metrics",
		"idekube.io/sidecar-sharding": "v1",
	}
	if eff.CABundle != "" && eff.ExistingCASecret == "" {
		podAnnotations["checksum/ca"] = sha256Hex(eff.CABundle)
	}

	podSpec := k8sPodSpec{
		ServiceAccountName:            fullname,
		TerminationGracePeriodSeconds: 30,
		Affinity: &k8sAffinity{
			PodAntiAffinity: k8sPodAntiAffinity{
				PreferredDuringSchedulingIgnoredDuringExecution: []k8sWeightedPodAffinity{{
					Weight: 100,
					PodAffinityTerm: k8sPodAffinityTerm{
						TopologyKey:   "kubernetes.io/hostname",
						LabelSelector: k8sLabelSelector{MatchLabels: selector},
					},
				}},
			},
		},
		AutomountServiceAccountToken: false,
		SecurityContext: k8sPodSecurityContext{
			RunAsNonRoot:   true,
			RunAsUser:      10001,
			SeccompProfile: &k8sSeccompProfile{Type: "RuntimeDefault"},
		},
		Containers: []k8sContainer{
			{
				Name:            "agent",
				Image:           agentImage,
				ImagePullPolicy: "IfNotPresent",
				Env:             env,
				Ports: []k8sContainerPort{
					{Name: "http", ContainerPort: 8081},
					{Name: "metrics", ContainerPort: agentMetricsPort},
				},
				StartupProbe: &k8sProbe{
					HTTPGet:          &k8sHTTPGetAction{Path: "/healthz/startup", Port: "metrics"},
					PeriodSeconds:    2,
					FailureThreshold: 30,
				},
				LivenessProbe: &k8sProbe{
					HTTPGet:          &k8sHTTPGetAction{Path: "/healthz/liveness", Port: "metrics"},
					PeriodSeconds:    10,
					TimeoutSeconds:   2,
					FailureThreshold: 3,
				},
				ReadinessProbe: &k8sProbe{
					HTTPGet:          &k8sHTTPGetAction{Path: "/healthz/readiness", Port: "metrics"},
					PeriodSeconds:    5,
					TimeoutSeconds:   2,
					FailureThreshold: 2,
				},
				Resources: k8sResources{
					Requests: map[string]string{"cpu": "50m", "memory": "128Mi"},
					Limits:   map[string]string{"cpu": "500m", "memory": "512Mi"},
				},
				SecurityContext: k8sContainerSecContext{
					AllowPrivilegeEscalation: false,
					ReadOnlyRootFilesystem:   true,
					Capabilities:             k8sCapabilities{Drop: []string{"ALL"}},
				},
				VolumeMounts: agentMounts,
			},
			{
				Name:            "gateway",
				Image:           envoyImage,
				ImagePullPolicy: "IfNotPresent",
				Args:            []string{"-c", "/etc/envoy/envoy.yaml", "--disable-hot-restart", "--log-level", "warn", "--concurrency", "2"},
				Lifecycle:       &k8sLifecycle{PreStop: k8sLifecycleHandler{Sleep: k8sSleepAction{Seconds: 10}}},
				Ports: []k8sContainerPort{
					{Name: "gateway", ContainerPort: gatewayPort},
					{Name: "envoy-metrics", ContainerPort: envoyMetricsPort},
				},
				ReadinessProbe: &k8sProbe{
					TCPSocket:     &k8sTCPSocketAction{Port: "gateway"},
					PeriodSeconds: 5,
				},
				Resources: k8sResources{
					Requests: map[string]string{"cpu": "100m", "memory": "128Mi"},
					Limits:   map[string]string{"cpu": "500m", "memory": "512Mi"},
				},
				SecurityContext: k8sContainerSecContext{
					AllowPrivilegeEscalation: false,
					ReadOnlyRootFilesystem:   true,
					Capabilities:             k8sCapabilities{Drop: []string{"ALL"}},
				},
				VolumeMounts: gatewayMounts,
			},
		},
		Volumes: volumes,
	}
	if eff.ImagePullSecret != "" {
		podSpec.ImagePullSecrets = []k8sLocalObjectRef{{Name: eff.ImagePullSecret}}
	}

	docs = append(docs, k8sDeployment{
		APIVersion: "apps/v1", Kind: "Deployment",
		Metadata: k8sMeta{Name: fullname, Namespace: agentNs, Labels: labels},
		Spec: k8sDeploymentSpec{
			Replicas:                eff.AgentReplicas,
			ProgressDeadlineSeconds: 300,
			Strategy: k8sDeployStrategy{
				Type:          "RollingUpdate",
				RollingUpdate: k8sRollingUpdate{MaxUnavailable: 0, MaxSurge: 1},
			},
			Selector: k8sLabelSelector{MatchLabels: selector},
			Template: k8sPodTemplateSpec{
				Metadata: k8sPodMeta{Labels: selector, Annotations: podAnnotations},
				Spec:     podSpec,
			},
		},
	})

	if eff.AgentReplicas > 1 {
		docs = append(docs, k8sPDB{
			APIVersion: "policy/v1", Kind: "PodDisruptionBudget",
			Metadata: k8sMeta{Name: fullname, Namespace: agentNs, Labels: labels},
			Spec: k8sPDBSpec{
				MinAvailable: 1,
				Selector:     k8sLabelSelector{MatchLabels: selector},
			},
		})
	}

	if eff.ExposureMode == ExposureIngress && eff.WorkspaceDomain != "" {
		wildcardHost := "*." + eff.WorkspaceDomain
		ing := k8sIngress{
			APIVersion: "networking.k8s.io/v1", Kind: "Ingress",
			Metadata: k8sMeta{
				Name:        fullname + "-gateway",
				Namespace:   agentNs,
				Labels:      labels,
				Annotations: eff.IngressAnnotations,
			},
			Spec: k8sIngressSpec{
				IngressClassName: eff.IngressClass,
				Rules: []k8sIngressRule{{
					Host: wildcardHost,
					HTTP: k8sHTTPIngressRule{
						Paths: []k8sHTTPIngressPath{{
							Path:     "/",
							PathType: "Prefix",
							Backend: k8sIngressBackend{
								Service: k8sIngressService{
									Name: fullname + "-gateway",
									Port: k8sIngressServicePort{Name: "http"},
								},
							},
						}},
					},
				}},
			},
		}
		if eff.TLSSecret != "" {
			ing.Spec.TLS = []k8sIngressTLS{{
				Hosts:      []string{wildcardHost},
				SecretName: eff.TLSSecret,
			}}
		}
		docs = append(docs, ing)
	}

	if eff.NetworkPolicyEnabled == nil || *eff.NetworkPolicyEnabled {
		var ingressRules []k8sNetPolIngressRow
		var gwPeers []k8sNetPolPeer
		if eff.ExposureMode == ExposureIngress {
			if eff.IngressNamespace != "" {
				gwPeers = append(gwPeers, k8sNetPolPeer{
					NamespaceSelector: &k8sLabelSelector{
						MatchLabels: map[string]string{"kubernetes.io/metadata.name": eff.IngressNamespace},
					},
				})
			} else {
				gwPeers = append(gwPeers, k8sNetPolPeer{
					NamespaceSelector: &k8sLabelSelector{
						MatchExpressions: []k8sLabelSelectorMatchExpr{{
							Key:      "kubernetes.io/metadata.name",
							Operator: "NotIn",
							Values:   []string{wsNs},
						}},
					},
				})
			}
		}
		for _, cidr := range eff.GatewayFrom {
			gwPeers = append(gwPeers, k8sNetPolPeer{
				IPBlock: &helmIPBlock{CIDR: cidr},
			})
		}
		if len(gwPeers) > 0 {
			ingressRules = append(ingressRules, k8sNetPolIngressRow{
				Ports: []k8sNetPolPort{{Port: "gateway"}},
				From:  gwPeers,
			})
		}
		ingressRules = append(ingressRules,
			k8sNetPolIngressRow{
				Ports: []k8sNetPolPort{{Port: "http"}},
				From: []k8sNetPolPeer{{
					NamespaceSelector: &k8sLabelSelector{
						MatchLabels: map[string]string{"kubernetes.io/metadata.name": wsNs},
					},
				}},
			},
			k8sNetPolIngressRow{
				Ports: []k8sNetPolPort{{Port: "metrics"}},
				From: []k8sNetPolPeer{{
					PodSelector: &k8sLabelSelector{MatchLabels: selector},
				}},
			},
		)
		docs = append(docs, k8sNetworkPolicy{
			APIVersion: "networking.k8s.io/v1", Kind: "NetworkPolicy",
			Metadata: k8sMeta{Name: fullname, Namespace: agentNs, Labels: labels},
			Spec: k8sNetworkPolicySpec{
				PodSelector: k8sLabelSelector{MatchLabels: selector},
				PolicyTypes: []string{"Ingress"},
				Ingress:     ingressRules,
			},
		})
	}

	return encodeYAML(docs...)
}

// RenderInstallArtifacts validates cfg and renders the authoritative Helm
// command, values.yaml, standalone kubectl manifest, warnings, and effective
// configuration for a worker.
func RenderInstallArtifacts(workerName string, cfg InstallConfig, token, platformExternalURL, version string) (WorkerInstallArtifacts, error) {
	if err := validateInstallToken(token); err != nil {
		return WorkerInstallArtifacts{}, err
	}
	norm, err := cfg.ValidateAndNormalize()
	if err != nil {
		return WorkerInstallArtifacts{}, err
	}
	name := cmp.Or(strings.TrimSpace(workerName), "worker")
	if !k8sLabelRe.MatchString(name) {
		return WorkerInstallArtifacts{}, apierr.Invalid("name: must be a valid DNS label (lower-case letters, digits and dashes, 1-63 chars)")
	}
	eff := resolveInstallConfig(name, norm, platformExternalURL)
	chartVer, imageTag, pinned := releaseSemver(version)

	valuesYAML, err := renderValuesYAML(norm, eff, token)
	if err != nil {
		return WorkerInstallArtifacts{}, err
	}
	manifestYAML, err := renderManifestYAML(name, eff, token, imageTag)
	if err != nil {
		return WorkerInstallArtifacts{}, err
	}
	return WorkerInstallArtifacts{
		HelmCommand:     renderHelmCommand(name, norm, eff, token, chartVer, pinned),
		ValuesYAML:      valuesYAML,
		ManifestYAML:    manifestYAML,
		Warnings:        computeInstallWarnings(name, eff, pinned),
		EffectiveConfig: eff,
	}, nil
}

func (w *Workers) platformExternalURL() string {
	if w == nil || w.d == nil || w.d.Settings == nil || !w.d.Settings.Has(platform.Section.Name()) {
		return ""
	}
	return platform.ExternalURL(w.d.Settings)
}

func (w *Workers) renderInstall(workerName string, cfg InstallConfig, token string) (WorkerInstallArtifacts, error) {
	return RenderInstallArtifacts(workerName, cfg, token, w.platformExternalURL(), config.Version)
}
