export default {
  title: 'Observability',
  description: 'What workspaces, volumes and nodes use, now and over time.',
  nav: { usage: 'Usage' },
  overTime: 'Over time',
  measure: 'Measure',
  span: 'Span',
  of: { cpu: 'CPU', memory: 'Memory', workspaces: 'Running workspaces', network: 'Traffic' },
  noHistory:
    'Set a Prometheus that scrapes the API servers in the observability settings to see how use went over time.',
  nothingYet: 'Nothing measured yet.',
  nodes: 'Nodes',
  noNodes: 'No worker tells what it uses',
  noNodesBody:
    'A worker tells once its chart lets its agents read what the kubelets say (agent.usage), within a minute.',
  busiest: 'Busiest workspaces',
  noneRunning: 'No workspace runs.',
  fullest: 'Fullest volumes',
  noneFull: 'No volume is 70% full.',
  used: 'Used',
  usingNow: 'Using now',
  traffic: 'Receives {rx}, sends {tx}',
  errors: {
    prometheus_unset: 'No Prometheus is set to keep the history.',
    prometheus_unreachable: 'Prometheus did not answer: {message}',
  },
  notices: {
    volume_full: {
      label: 'A volume is nearly full',
      title: 'The volume {name} is {percent}% full',
      body: 'The volume {name} holds {used} of its {size}. Make room, or grow it, before it is full: writing to a full volume fails.',
    },
  },
  settings: {
    sections: { observability: 'Observability' },
    fields: {
      observability: {
        prometheus_url: 'Prometheus',
        volume_full_percent: 'Tell when a volume is this full',
      },
    },
    hints: {
      observability: {
        prometheus_url:
          'One that scrapes the API servers, e.g. http://idekube-prometheus:9090; the chart sets the one it deploys. Empty shows only what is used now.',
        volume_full_percent: 'In percent; 0 tells nobody.',
      },
    },
  },
}
