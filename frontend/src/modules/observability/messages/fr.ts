export default {
  title: 'Observabilité',
  description:
    'Ce qu’utilisent les espaces de travail, les volumes et les nœuds, maintenant et au fil du temps.',
  nav: { usage: 'Utilisation' },
  overTime: 'Au fil du temps',
  measure: 'Mesure',
  span: 'Période',
  of: { cpu: 'CPU', memory: 'Mémoire', workspaces: 'Espaces en marche', network: 'Trafic' },
  noHistory:
    'Indiquez dans les paramètres d’observabilité un Prometheus qui collecte les serveurs d’API pour voir l’évolution.',
  nothingYet: 'Rien de mesuré pour l’instant.',
  nodes: 'Nœuds',
  noNodes: 'Aucun nœud de travail ne dit ce qu’il utilise',
  noNodesBody:
    'Un nœud de travail le dit, dans la minute, dès que son chart laisse ses agents lire ce que disent les kubelets (agent.usage).',
  busiest: 'Espaces les plus actifs',
  noneRunning: 'Aucun espace ne tourne.',
  fullest: 'Volumes les plus pleins',
  noneFull: 'Aucun volume n’est plein à 70 %.',
  used: 'Utilisé',
  usingNow: 'Utilise maintenant',
  traffic: 'Reçoit {rx}, envoie {tx}',
  errors: {
    prometheus_unset: 'Aucun Prometheus n’est indiqué pour garder l’historique.',
    prometheus_unreachable: 'Prometheus n’a pas répondu : {message}',
  },
  notices: {
    volume_full: {
      label: 'Un volume est presque plein',
      title: 'Le volume {name} est plein à {percent} %',
      body: 'Le volume {name} contient {used} sur {size}. Faites de la place ou agrandissez-le avant qu’il soit plein : écrire sur un volume plein échoue.',
    },
  },
  settings: {
    sections: { observability: 'Observabilité' },
    fields: {
      observability: {
        prometheus_url: 'Prometheus',
        volume_full_percent: 'Prévenir quand un volume est plein à',
      },
    },
    hints: {
      observability: {
        prometheus_url:
          'Un Prometheus qui collecte les serveurs d’API, p. ex. http://idekube-prometheus:9090 ; le chart indique celui qu’il déploie. Vide ne montre que l’utilisation actuelle.',
        volume_full_percent: 'En pour cent ; 0 ne prévient personne.',
      },
    },
  },
}
