---
title: Network
---

The network plugin keeps workspaces from reaching each other, so that a workspace someone breaks into is no way into the others. Administrators and workspaces add rules on top. Turn it on on the **Plugins** page.

Rules become a NetworkPolicy for each workspace, which the cluster's network enforces. Calico, Cilium and Antrea enforce NetworkPolicy, Flannel alone does not. Where the network does not, the policies exist and change nothing.

## What a workspace exchanges

With the plugin on and no rules:

- a workspace is reached by its worker alone: the gateway that serves it, and the agent that serves its files and tasks;
- it reaches anything, and always its worker and DNS.

Rules are then read in order, and **the first rule that decides about some traffic wins**. First come the administrators' rules, then the workspace's own. What no rule decides keeps the default: nothing else reaches a workspace, and the workspace reaches anything else.

## Administrators' rules

Administrators with `settings:write` keep an ordered list of rules on the **Network** page, or as the `network` settings section:

```yaml
settings:
  network:
    rules:
      # Cloud metadata holds the node's credentials.
      - {direction: egress, action: deny, protocol: any, peer: 169.254.169.254}
      # The object store is internal, but workspaces fetch from it.
      - {direction: egress, action: allow, protocol: tcp, ports: "8333", peer: 10.42.7.0/24}
      - {direction: egress, action: deny, protocol: any, peer: 10.0.0.0/8}
      # No SSH between workspaces, whatever else they allow.
      - {direction: ingress, action: deny, protocol: tcp, ports: "22", peer: workspaces}
      # Workspaces of a team reach each other.
      - {direction: ingress, action: allow, protocol: any, peer: team}
```

| Field | Values |
|---|---|
| `direction` | `ingress`: who reaches the workspace; `egress`: what it reaches. |
| `action` | `allow` or `deny`. |
| `protocol` | `any`, `tcp` or `udp`. |
| `ports` | A port, a range such as `8000-8100`, or empty for every port. |
| `peer` | For `ingress`, `workspaces` (every workspace of the worker) or `team` (those of the workspace's team). For `egress`, an address or an address block. |
| `note` | Free text. |

Running workspaces take changed rules within a minute, without a restart.

## A workspace's rules

In a workspace's drawer, under **Network**, whoever may change the workspace lets in the whole team, or one workspace of the team, on a protocol and ports. These rules come after the administrators' rules: an administrator's deny cannot be undone by a workspace. A rule about a workspace goes when that workspace is deleted. Changes are audited as `network.update`.

The drawer also lists the administrators' rules that concern the workspace.

## Limits

- **Protocols.** NetworkPolicy names TCP and UDP ports. Other protocols, ICMP among them, pass where a rule allows all traffic, unless an earlier rule has taken some of it.
- **Addresses.** Egress rules match destinations by address, pods of the cluster included. A service is matched by the addresses of its pods, not by its cluster IP.
- **Ingress.** Ingress rules name workspaces, not addresses. Nothing outside the worker reaches a workspace but through its gateway.

## Turning it off

Workspaces lose their policies within a minute and exchange anything again. The rules are kept for when the plugin is turned on again.
