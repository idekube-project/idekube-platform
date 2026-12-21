package kubernetes

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"time"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/intstr"
	metav1ac "k8s.io/client-go/applyconfigurations/meta/v1"
	networkingv1ac "k8s.io/client-go/applyconfigurations/networking/v1"

	"github.com/idekube-project/idekube-platform/backend/core/logging"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

const (
	// Deterministic SHA-256 hash of a NetworkPolicy's spec so unchanged
	// policies skip Server-Side Apply completely.
	NetworkSpecAnnotation = "idekube.io/network-spec"
	// Base name of each release's policy guarding sidecar ports 7070..7071 for its
	// workspace pods when workspace network isolation is disabled.
	SharedSidecarGuardPolicy = "idekube-sidecar-guard"
)

// Agent is the worker's own pods: they always reach workspaces, which always
// reach them on the agent's sidecar/transfer port.
type Agent struct {
	Namespace string
	Labels    map[string]string
	// TCP port workspaces may reach on agent pods (defaults to worker.AgentPort = 8081).
	Port uint32
	// The ConfigMap, in Namespace, where the agent keeps what it saw of the
	// control plane; none keeps it in memory only.
	Memory string
	// The Lease, in Namespace, the worker's agents in the cluster elect their
	// leader with; none leads alone.
	Lease string
	// The agents' own Deployment, in Namespace, when their chart lets them
	// roll it out to another release.
	Deployment string
}

func (a Agent) port() uint32 {
	if a.Port > 0 {
		return a.Port
	}
	return worker.AgentPort
}

// AgentLabel names, on every object an agent makes, the installation of
// the agent that made it: two workers' agents in one namespace keep to
// their own objects.
const AgentLabel = "idekube.io/agent"

// Owned are the labels of every object the agent makes, by which it finds
// its own: the platform's, and the agent's installation, its Helm release.
func (a Agent) Owned() map[string]string {
	owned := maps.Clone(managedBy)
	if instance := a.Labels["app.kubernetes.io/instance"]; instance != "" {
		owned[AgentLabel] = instance
	}
	return owned
}

// ParseAgent reads the agent's namespace and the labels of its pods, given
// as k=v,k=v.
func ParseAgent(namespace, given string) (Agent, error) {
	set, err := labels.ConvertSelectorToLabelsMap(given)
	return Agent{Namespace: namespace, Labels: set}, err
}

func (a Agent) peer() *networkingv1ac.NetworkPolicyPeerApplyConfiguration {
	return networkingv1ac.NetworkPolicyPeer().
		WithNamespaceSelector(metav1ac.LabelSelector().WithMatchLabels(map[string]string{corev1.LabelMetadataName: a.Namespace})).
		WithPodSelector(metav1ac.LabelSelector().WithMatchLabels(a.Labels))
}

var protocols = map[workerv1.Protocol]corev1.Protocol{
	workerv1.Protocol_PROTOCOL_TCP: corev1.ProtocolTCP,
	workerv1.Protocol_PROTOCOL_UDP: corev1.ProtocolUDP,
}

func ports(ranges []*workerv1.PortRange) []*networkingv1ac.NetworkPolicyPortApplyConfiguration {
	out := make([]*networkingv1ac.NetworkPolicyPortApplyConfiguration, 0, len(ranges))
	for _, r := range ranges {
		port := networkingv1ac.NetworkPolicyPort().WithProtocol(protocols[r.Protocol]).WithPort(intstr.FromInt32(int32(r.First)))
		if r.Last > r.First {
			port.WithEndPort(int32(r.Last))
		}
		out = append(out, port)
	}
	return out
}

func peers(given []*workerv1.NetworkPeer) []*networkingv1ac.NetworkPolicyPeerApplyConfiguration {
	out := make([]*networkingv1ac.NetworkPolicyPeerApplyConfiguration, 0, len(given))
	for _, p := range given {
		switch peer := p.Peer.(type) {
		case *workerv1.NetworkPeer_Addresses:
			out = append(out, networkingv1ac.NetworkPolicyPeer().WithIPBlock(
				networkingv1ac.IPBlock().WithCIDR(peer.Addresses.Cidr).WithExcept(peer.Addresses.Except...)))
		case *workerv1.NetworkPeer_Workspaces:
			out = append(out, networkingv1ac.NetworkPolicyPeer().WithPodSelector(workspaces(peer.Workspaces)))
		}
	}
	return out
}

// workspaces selects the workspaces a peer names, among the pods of the
// namespace.
func workspaces(w *workerv1.WorkspacesPeer) *metav1ac.LabelSelectorApplyConfiguration {
	selector := metav1ac.LabelSelector().WithMatchExpressions(
		metav1ac.LabelSelectorRequirement().WithKey(WorkspaceLabel).WithOperator(metav1.LabelSelectorOpExists))
	require := func(key string, op metav1.LabelSelectorOperator, values ...string) {
		if len(values) > 0 && values[0] != "" {
			selector.WithMatchExpressions(metav1ac.LabelSelectorRequirement().WithKey(key).WithOperator(op).WithValues(values...))
		}
	}
	require(worker.TeamLabel, metav1.LabelSelectorOpIn, w.Team)
	require(worker.TeamLabel, metav1.LabelSelectorOpNotIn, w.ExceptTeam)
	require(WorkspaceLabel, metav1.LabelSelectorOpIn, w.Ids...)
	require(WorkspaceLabel, metav1.LabelSelectorOpNotIn, w.ExceptIds...)
	return selector
}

// dnsPeers are the cluster's DNS servers, which a restricted workspace may
// ask on port 53 and nothing else there may: port 53 of any host would carry
// whatever a workspace tunnels through it. None named is any host.
func dnsPeers(dns worker.DNSConfig) []*networkingv1ac.NetworkPolicyPeerApplyConfiguration {
	var out []*networkingv1ac.NetworkPolicyPeerApplyConfiguration
	if len(dns.PodLabels) > 0 {
		out = append(out, networkingv1ac.NetworkPolicyPeer().
			WithNamespaceSelector(metav1ac.LabelSelector().WithMatchLabels(map[string]string{corev1.LabelMetadataName: dns.Namespace})).
			WithPodSelector(metav1ac.LabelSelector().WithMatchLabels(dns.PodLabels)))
	}
	for _, cidr := range dns.CIDRs {
		out = append(out, networkingv1ac.NetworkPolicyPeer().WithIPBlock(networkingv1ac.IPBlock().WithCIDR(cidr)))
	}
	return out
}

// nonSidecarPorts allows all TCP and UDP ports outside the sidecar ports
// (SidecarPort and SidecarAgentPort).
func nonSidecarPorts() []*workerv1.PortRange {
	return []*workerv1.PortRange{
		{Protocol: workerv1.Protocol_PROTOCOL_TCP, First: 1, Last: worker.SidecarPort - 1},
		{Protocol: workerv1.Protocol_PROTOCOL_TCP, First: worker.SidecarAgentPort + 1, Last: 65535},
		{Protocol: workerv1.Protocol_PROTOCOL_UDP, First: 1, Last: worker.SidecarPort - 1},
		{Protocol: workerv1.Protocol_PROTOCOL_UDP, First: worker.SidecarAgentPort + 1, Last: 65535},
	}
}

// carveSidecarPorts removes SidecarPort..SidecarAgentPort from an ingress
// rule's port list so non-agent peers can never reach sidecar listeners. Empty
// input means all ports and expands to nonSidecarPorts(); a non-empty input
// whose ranges all fall within the sidecar ports returns nil so the caller
// drops the rule rather than emitting an empty ports list (which allows all).
func carveSidecarPorts(ranges []*workerv1.PortRange) []*workerv1.PortRange {
	if len(ranges) == 0 {
		return nonSidecarPorts()
	}
	const lo, hi = uint32(worker.SidecarPort), uint32(worker.SidecarAgentPort)
	out := make([]*workerv1.PortRange, 0, len(ranges))
	for _, r := range ranges {
		first, last := r.First, r.Last
		if last == 0 {
			last = first
		}
		if last < lo || first > hi {
			out = append(out, &workerv1.PortRange{Protocol: r.Protocol, First: first, Last: last})
			continue
		}
		if first < lo {
			out = append(out, &workerv1.PortRange{Protocol: r.Protocol, First: first, Last: lo - 1})
		}
		if last > hi {
			out = append(out, &workerv1.PortRange{Protocol: r.Protocol, First: hi + 1, Last: last})
		}
	}
	return out
}

func policySpecDigest(spec *networkingv1ac.NetworkPolicySpecApplyConfiguration) string {
	raw, err := json.Marshal(spec)
	if err != nil {
		panic(err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:16])
}

func (a Agent) guardName() string {
	instance := a.Labels["app.kubernetes.io/instance"]
	if instance == "" {
		return SharedSidecarGuardPolicy
	}
	sum := sha256.Sum256([]byte(instance))
	return SharedSidecarGuardPolicy + "-" + hex.EncodeToString(sum[:8])
}

// A guard allows non-sidecar ingress. Its selector must exclude every pod
// of other agents, including when this agent runs without a release label.
func BuildSharedSidecarGuardPolicy(namespace string, agent Agent) *networkingv1ac.NetworkPolicyApplyConfiguration {
	if agent.Namespace == "" || len(agent.Labels) == 0 {
		return nil
	}
	owned := agent.Owned()
	selector := metav1ac.LabelSelector().WithMatchLabels(owned).
		WithMatchExpressions(metav1ac.LabelSelectorRequirement().WithKey(WorkspaceLabel).WithOperator(metav1.LabelSelectorOpExists))
	if owned[AgentLabel] == "" {
		selector.WithMatchExpressions(metav1ac.LabelSelectorRequirement().WithKey(AgentLabel).WithOperator(metav1.LabelSelectorOpDoesNotExist))
	}
	policy := networkingv1ac.NetworkPolicySpec().WithPodSelector(selector).
		WithPolicyTypes(networkingv1.PolicyTypeIngress).
		WithIngress(
			networkingv1ac.NetworkPolicyIngressRule().
				WithFrom(agent.peer()).
				WithPorts(ports([]*workerv1.PortRange{
					{Protocol: workerv1.Protocol_PROTOCOL_TCP, First: worker.SidecarPort, Last: worker.SidecarAgentPort},
				})...),
			networkingv1ac.NetworkPolicyIngressRule().
				WithPorts(ports(nonSidecarPorts())...),
		)
	return networkingv1ac.NetworkPolicy(agent.guardName(), namespace).
		WithLabels(owned).
		WithAnnotations(map[string]string{NetworkSpecAnnotation: policySpecDigest(policy)}).
		WithSpec(policy)
}

// BuildNetworkPolicy builds a per-workspace NetworkPolicy when network
// isolation is enabled (spec.Network != nil). When spec.Network == nil, it
// returns nil so the driver relies on the single shared idekube-sidecar-guard
// policy instead of N per-workspace policies.
func BuildNetworkPolicy(spec *workerv1.WorkspaceSpec, namespace string, agent Agent, dns worker.DNSConfig) (*networkingv1ac.NetworkPolicyApplyConfiguration, error) {
	given := spec.Network
	if given == nil {
		return nil, nil
	}
	if agent.Namespace == "" || len(agent.Labels) == 0 {
		logging.For("kubernetes").Warn("cannot build network policy: agent namespace or pod labels not configured", "workspace", spec.Id)
		return nil, Unoffered{What: "network isolation"}
	}
	objectLabels := agent.Owned()
	objectLabels[WorkspaceLabel] = spec.Id
	agentPort := agent.port()
	policy := networkingv1ac.NetworkPolicySpec().
		WithPodSelector(metav1ac.LabelSelector().WithMatchLabels(map[string]string{WorkspaceLabel: spec.Id})).
		WithPolicyTypes(networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress).
		WithIngress(networkingv1ac.NetworkPolicyIngressRule().WithFrom(agent.peer())).
		WithEgress(
			// Restrict workspace egress to agent pods to the agent HTTP port only
			// (never Envoy :8080/:8443 or separate metrics ports).
			networkingv1ac.NetworkPolicyEgressRule().WithTo(agent.peer()).WithPorts(ports([]*workerv1.PortRange{
				{Protocol: workerv1.Protocol_PROTOCOL_TCP, First: agentPort, Last: agentPort},
			})...),
			networkingv1ac.NetworkPolicyEgressRule().WithTo(dnsPeers(dns)...).WithPorts(ports([]*workerv1.PortRange{
				{Protocol: workerv1.Protocol_PROTOCOL_UDP, First: 53, Last: 53},
				{Protocol: workerv1.Protocol_PROTOCOL_TCP, First: 53, Last: 53},
			})...),
		)
	for _, rule := range given.Ingress {
		carved := carveSidecarPorts(rule.Ports)
		if len(carved) == 0 {
			continue
		}
		policy.WithIngress(networkingv1ac.NetworkPolicyIngressRule().WithFrom(peers(rule.Peers)...).WithPorts(ports(carved)...))
	}
	for _, rule := range given.Egress {
		policy.WithEgress(networkingv1ac.NetworkPolicyEgressRule().WithTo(peers(rule.Peers)...).WithPorts(ports(rule.Ports)...))
	}
	return networkingv1ac.NetworkPolicy(WorkspaceName(spec.Id), namespace).
		WithLabels(objectLabels).
		WithAnnotations(map[string]string{NetworkSpecAnnotation: policySpecDigest(policy)}).
		WithSpec(policy), nil
}

// applyNetworkPolicy skips Server-Side Apply when the synced informer already
// holds the policy with the exact NetworkSpecAnnotation digest and worker label.
func (d *Driver) applyNetworkPolicy(ctx context.Context, policy *networkingv1ac.NetworkPolicyApplyConfiguration) error {
	if policy == nil || policy.Name == nil {
		return nil
	}
	wantHash := policy.Annotations[NetworkSpecAnnotation]
	if wantHash != "" {
		if v := d.views.Load(); v != nil {
			if existing, err := v.policies.NetworkPolicies(d.namespace).Get(*policy.Name); err == nil {
				if existing.Annotations[NetworkSpecAnnotation] == wantHash && existing.Labels[WorkerLabel] == policy.Labels[WorkerLabel] {
					return nil
				}
			}
		}
	}
	_, err := d.client.NetworkingV1().NetworkPolicies(d.namespace).Apply(ctx, policy, applyOptions)
	return err
}

type sharedGuardState int32

const (
	guardUnknown sharedGuardState = iota
	guardPresent
	guardAbsent
)

func (d *Driver) guard(ctx context.Context, name string, live bool) (*networkingv1.NetworkPolicy, error) {
	var policy *networkingv1.NetworkPolicy
	var err error
	if v := d.views.Load(); v != nil && !live {
		policy, err = v.policies.NetworkPolicies(d.namespace).Get(name)
	} else {
		policy, err = d.client.NetworkingV1().NetworkPolicies(d.namespace).Get(ctx, name, metav1.GetOptions{})
	}
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	return policy, err
}

func (d *Driver) ownsGuard(p *networkingv1.NetworkPolicy) bool {
	return !d.foreignAgent(p) && d.owned().Matches(labels.Set(p.Labels))
}

func (d *Driver) probeSharedGuard(ctx context.Context) (sharedGuardState, error) {
	if d.views.Load() == nil {
		if state := sharedGuardState(d.guardState.Load()); state != guardUnknown {
			return state, nil
		}
	}
	p, err := d.guard(ctx, d.agent.guardName(), false)
	if err != nil {
		return guardUnknown, err
	}
	// A scoped replacement can be newer than the informer. Confirm the
	// live object before deciding there is no guard to retire.
	if p == nil && sharedGuardState(d.guardState.Load()) == guardPresent {
		p, err = d.guard(ctx, d.agent.guardName(), true)
		if err != nil {
			return guardUnknown, err
		}
	}
	state := guardAbsent
	if p != nil && d.ownsGuard(p) {
		state = guardPresent
	}
	d.guardState.Store(int32(state))
	return state, nil
}

func (d *Driver) deleteGuard(ctx context.Context, p *networkingv1.NetworkPolicy) error {
	return ignoreNotFound(d.client.NetworkingV1().NetworkPolicies(d.namespace).Delete(ctx, p.Name, metav1.DeleteOptions{
		Preconditions: &metav1.Preconditions{UID: &p.UID, ResourceVersion: &p.ResourceVersion},
	}))
}

// A previous release may have left a broad guard in place. Keep coverage
// while replacing it, including after an agent upgrade with no spec changes.
func (d *Driver) migrateSharedGuard(ctx context.Context) error {
	if d.views.Load() == nil || d.worker.Load() == nil || d.agent.Namespace == "" || len(d.agent.Labels) == 0 {
		return nil
	}
	legacy, err := d.guard(ctx, SharedSidecarGuardPolicy, false)
	if err != nil || legacy == nil || !d.ownsGuard(legacy) {
		return err
	}
	if legacy.Name == d.agent.guardName() && legacy.Annotations[NetworkSpecAnnotation] == BuildSharedSidecarGuardPolicy(d.namespace, d.agent).Annotations[NetworkSpecAnnotation] {
		return nil
	}
	// A cached replacement may already have been removed during isolation.
	if err := d.ensureSharedSidecarGuard(ctx, true); err != nil {
		return err
	}
	if d.agent.guardName() != legacy.Name {
		if err := d.deleteGuard(ctx, legacy); err != nil {
			return err
		}
	}
	return d.removeSharedSidecarGuardIfCovered(ctx, "")
}

func (d *Driver) ensureSharedSidecarGuard(ctx context.Context, live bool) error {
	guard := BuildSharedSidecarGuardPolicy(d.namespace, d.agent)
	if guard == nil {
		return nil
	}
	existing, err := d.guard(ctx, *guard.Name, live)
	if err != nil {
		return err
	}
	if existing != nil {
		if !d.ownsGuard(existing) {
			return fmt.Errorf("%w: shared guard belongs to another worker", worker.ErrForeignObject)
		}
		guard.WithResourceVersion(existing.ResourceVersion)
	}
	d.guardEnsureEpoch.Add(1)
	if existing == nil || existing.Annotations[NetworkSpecAnnotation] != guard.Annotations[NetworkSpecAnnotation] {
		if _, err := d.client.NetworkingV1().NetworkPolicies(d.namespace).Apply(ctx, guard, applyOptions); err != nil {
			return err
		}
	}
	d.guardState.Store(int32(guardPresent))
	return nil
}

// removeSharedSidecarGuardIfCovered keeps the shared guard
// policy intact throughout an isolation=false -> true transition so queued
// workspaces never lose sidecar port 7070..7071 protection. Only once a live
// API server check confirms every running owned workspace has its own
// per-workspace NetworkPolicy is the shared guard deleted, preventing its
// non-sidecar allow-all rule from relaxing per-workspace ingress isolation
// under Kubernetes's additive NetworkPolicy union semantics.
// Concurrent transition calls coalesce via singleflight while preserving all
// three live API-server List checks and re-checking if more workspaces became
// covered while a pass was in flight.
func (d *Driver) removeSharedSidecarGuardIfCovered(ctx context.Context, coveredWorkspaceID string) error {
	state, err := d.probeSharedGuard(ctx)
	if err != nil || state != guardPresent {
		return err
	}
	if coveredWorkspaceID != "" {
		d.guardMu.Lock()
		if d.guardPendingCovered == nil {
			d.guardPendingCovered = map[string]struct{}{}
		}
		d.guardPendingCovered[coveredWorkspaceID] = struct{}{}
		d.guardMu.Unlock()
	}
	d.guardEpoch.Add(1)

	ch := d.guardGroup.DoChan("shared-sidecar-guard", func() (any, error) {
		checkCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		for {
			epoch := d.guardEpoch.Load()
			d.guardMu.Lock()
			covered := d.guardPendingCovered
			d.guardPendingCovered = nil
			d.guardMu.Unlock()
			deleted, err := d.checkAndRemoveSharedSidecarGuard(checkCtx, covered)
			if err != nil {
				return nil, err
			}
			if deleted || d.guardEpoch.Load() == epoch {
				return nil, nil
			}
		}
	})
	select {
	case <-ctx.Done():
		return ctx.Err()
	case res := <-ch:
		return res.Err
	}
}

func (d *Driver) checkAndRemoveSharedSidecarGuard(ctx context.Context, covered map[string]struct{}) (bool, error) {
	ensureEpoch := d.guardEnsureEpoch.Load()
	state, err := d.probeSharedGuard(ctx)
	if err != nil || state != guardPresent {
		return false, err
	}
	listOpts := metav1.ListOptions{LabelSelector: d.owned().String()}
	sets, err := d.client.AppsV1().StatefulSets(d.namespace).List(ctx, listOpts)
	if err != nil {
		return false, err
	}
	policies, err := d.client.NetworkingV1().NetworkPolicies(d.namespace).List(ctx, listOpts)
	if err != nil {
		return false, err
	}
	var guard *networkingv1.NetworkPolicy
	hasPolicy := make(map[string]bool, len(policies.Items)+len(covered))
	for id := range covered {
		hasPolicy[id] = true
	}
	guardName := d.agent.guardName()
	for i := range policies.Items {
		p := &policies.Items[i]
		if d.foreignAgent(p) {
			continue
		}
		if p.Name == guardName && d.ownsGuard(p) {
			guard = p
		}
		if id := p.Labels[WorkspaceLabel]; id != "" {
			hasPolicy[id] = true
		}
	}
	if guard == nil || len(hasPolicy) == 0 {
		return false, nil
	}
	foreignWorkspaces := map[string]bool{}
	for i := range sets.Items {
		s := &sets.Items[i]
		if _, foreign := d.foreignWorker(s); foreign {
			if id := s.Labels[WorkspaceLabel]; id != "" {
				foreignWorkspaces[id] = true
			}
			continue
		}
		if id := s.Labels[WorkspaceLabel]; id != "" && replicas(s) > 0 && !hasPolicy[id] {
			return false, nil
		}
	}
	pods, err := d.client.CoreV1().Pods(d.namespace).List(ctx, listOpts)
	if err != nil {
		return false, err
	}
	for i := range pods.Items {
		pod := &pods.Items[i]
		if d.foreignAgent(pod) || !activePod(pod) {
			continue
		}
		if id := pod.Labels[WorkspaceLabel]; id != "" && !foreignWorkspaces[id] && !hasPolicy[id] {
			return false, nil
		}
	}
	// Abort deletion if a concurrent ensureSharedSidecarGuard or unrestrict ran
	// while this check was in flight.
	if d.guardEnsureEpoch.Load() != ensureEpoch {
		return false, nil
	}
	if err := d.deleteGuard(ctx, guard); err != nil {
		return false, err
	}
	d.guardState.Store(int32(guardAbsent))
	return true, nil
}

func activePod(pod *corev1.Pod) bool {
	return pod.Status.Phase != corev1.PodFailed && pod.Status.Phase != corev1.PodSucceeded
}

// unrestrict removes the per-workspace network policy of a workspace, if it has one.
func (d *Driver) unrestrict(ctx context.Context, id string) error {
	d.guardEnsureEpoch.Add(1)
	d.guardMu.Lock()
	delete(d.guardPendingCovered, id)
	d.guardMu.Unlock()
	if v := d.views.Load(); v != nil {
		if _, err := v.policies.NetworkPolicies(d.namespace).Get(WorkspaceName(id)); err != nil {
			return ignoreNotFound(err)
		}
	}
	return ignoreNotFound(d.client.NetworkingV1().NetworkPolicies(d.namespace).Delete(ctx, WorkspaceName(id), metav1.DeleteOptions{}))
}
