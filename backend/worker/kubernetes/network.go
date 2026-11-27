package kubernetes

import (
	"context"
	"maps"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/intstr"
	metav1ac "k8s.io/client-go/applyconfigurations/meta/v1"
	networkingv1ac "k8s.io/client-go/applyconfigurations/networking/v1"

	"github.com/idekube-project/idekube-platform/backend/core/logging"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

// Agent is the worker's own pods: they always reach workspaces, which always
// reach them.
type Agent struct {
	Namespace string
	Labels    map[string]string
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

// BuildNetworkPolicy is what a workspace may exchange, as the cluster enforces
// it. Whenever the agent knows its own namespace and pod labels, a policy is
// always generated so the sidecar ports (7070 and 7071) are reachable only
// from worker agent pods, even when workspace network isolation is disabled.
func BuildNetworkPolicy(spec *workerv1.WorkspaceSpec, namespace string, agent Agent, dns worker.DNSConfig) (*networkingv1ac.NetworkPolicyApplyConfiguration, error) {
	given := spec.Network
	if agent.Namespace == "" || len(agent.Labels) == 0 {
		if given != nil {
			logging.For("kubernetes").Warn("cannot build network policy: agent namespace or pod labels not configured", "workspace", spec.Id)
			return nil, Unoffered{What: "network isolation"}
		}
		return nil, nil
	}
	objectLabels := agent.Owned()
	objectLabels[WorkspaceLabel] = spec.Id
	if given == nil {
		policy := networkingv1ac.NetworkPolicySpec().
			WithPodSelector(metav1ac.LabelSelector().WithMatchLabels(map[string]string{WorkspaceLabel: spec.Id})).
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
		return networkingv1ac.NetworkPolicy(WorkspaceName(spec.Id), namespace).WithLabels(objectLabels).WithSpec(policy), nil
	}
	policy := networkingv1ac.NetworkPolicySpec().
		WithPodSelector(metav1ac.LabelSelector().WithMatchLabels(map[string]string{WorkspaceLabel: spec.Id})).
		WithPolicyTypes(networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress).
		WithIngress(networkingv1ac.NetworkPolicyIngressRule().WithFrom(agent.peer())).
		WithEgress(
			networkingv1ac.NetworkPolicyEgressRule().WithTo(agent.peer()),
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
	return networkingv1ac.NetworkPolicy(WorkspaceName(spec.Id), namespace).WithLabels(objectLabels).WithSpec(policy), nil
}

// unrestrict removes the network policy of a workspace, if it has one.
func (d *Driver) unrestrict(ctx context.Context, id string) error {
	if v := d.views.Load(); v != nil {
		if _, err := v.policies.NetworkPolicies(d.namespace).Get(WorkspaceName(id)); err != nil {
			return ignoreNotFound(err)
		}
	}
	return ignoreNotFound(d.client.NetworkingV1().NetworkPolicies(d.namespace).Delete(ctx, WorkspaceName(id), metav1.DeleteOptions{}))
}
