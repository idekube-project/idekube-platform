export default {
  title: 'Clusters',
  description:
    'Runs several workspaces as the nodes of one cluster, scheduled all at once or not at all, which reach each other by name and over ssh.',
  nav: { clusters: 'Clusters' },
  create: 'Create cluster',
  created: 'Cluster “{name}” created',
  edit: 'Edit {name}',
  saved: 'Cluster “{name}” updated',
  size: 'Nodes',
  sizeHint:
    'Each node is a workspace created from this template. All nodes start together or not at all.',
  sizeHintMax:
    'Each node is a workspace created from this template (at most {max} nodes). All nodes start together or not at all.',
  perNode: 'Each node',
  shared: 'Shared volumes',
  sharedHint:
    'Volumes every node mounts, e.g. for data they work on together; only shared ones can be.',
  nodes: 'Nodes',
  node: 'node-{rank}',
  nodeOf: '{cluster} · node-{rank}',
  member:
    'This workspace is node-{rank} of cluster “{cluster}”: it starts, stops and goes with it.',
  open: 'Open the cluster',
  started: 'Cluster “{name}” starting',
  stopped: 'Cluster “{name}” stopping',
  deleted: 'Cluster “{name}” deleted',
  deleteTitle: 'Delete cluster “{name}”?',
  deleteBody:
    'Every node and its home volume are deleted. Shared volumes are kept. This cannot be undone.',
  growHint: 'Adds {count} node(s) made like node-0; the others keep running as they are.',
  shrinkHint: 'Removes {nodes} with their home volumes; the others keep running as they are.',
  shrinkTitle: 'Remove nodes of {name}?',
  shrinkBody:
    '{nodes} and their home volumes are deleted. The other nodes keep running. This cannot be undone.',
  storageHint:
    'Each node gets a home volume of this size; nodes added later get one like node-0’s.',
  variablesHint:
    'Set on every node alike, and on nodes added later. Shells and SSH sessions opened afterwards see them.',
  restartNote: 'Its nodes run: they restart, together, to take this.',
  reason: {
    unschedulable: 'Stopped: not enough capacity was available for all nodes in time.',
    idle: 'Stopped: no node was used for its idle timeout.',
    node: 'Stopped: the platform stopped one of its nodes.',
  },
  emptyTitle: 'No clusters yet',
  emptyBody:
    'A cluster runs several workspaces together, which reach each other as node-0, node-1… over ssh.',
  audit: {
    create: 'Created a cluster',
    update: 'Changed a cluster',
    start: 'Started a cluster',
    stop: 'Stopped a cluster',
    delete: 'Deleted a cluster',
  },
  notices: {
    unschedulable: {
      label: 'A cluster stopped for want of room',
      title: 'Your cluster {name} was stopped: no room for it',
      body: 'Your cluster {name} was stopped because not enough capacity was available for all nodes in time. Start it again later, or make it smaller.',
    },
    idle: {
      label: 'A cluster stopped for idleness',
      title: 'Your cluster {name} was stopped',
      body: 'Your cluster {name} was stopped because nobody used any of its nodes for a while. Start it again whenever you need it.',
    },
  },
  phase: { unschedulable: 'Unschedulable', degraded: 'Degraded' },
  settings: {
    sections: { cluster: 'Clusters' },
    fields: { cluster: { max_size: 'Most nodes', start_timeout_s: 'Time to start' } },
    hints: {
      cluster: {
        start_timeout_s: 'A cluster whose nodes do not all run by then is stopped whole.',
      },
    },
  },
}
