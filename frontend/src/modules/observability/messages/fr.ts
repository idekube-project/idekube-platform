export default {
  title: 'Observabilité',
  description:
    'Ce qu’utilisent les espaces de travail, les volumes et les nœuds, maintenant et au fil du temps.',
  nav: { usage: 'Métriques' },
  overTime: 'Au fil du temps',
  measure: 'Mesure',
  span: 'Période',
  refresh: 'Actualiser',
  workerFilter: 'Filtrer par nœud de travail',
  allWorkers: 'Tous les nœuds',
  scopeSummary: '{workers} nœuds de travail · {nodes} hôtes',
  clusterCpu: 'CPU du cluster',
  clusterMemory: 'Mémoire du cluster',
  nodeStorage: 'Disque des nœuds',
  volumeStorage: 'Stockage des volumes',
  volumesSummary: 'Volumes : {used} / {capacity}',
  gpuUtilization: 'Utilisation GPU moyenne',
  gpuAllocation: 'GPU alloués',
  gpuAllocated: '{used} / {total} GPU',
  gpuMemory: 'VRAM : {used} / {total}',
  history: 'Historique',
  nodeHistory: 'Historique du nœud',
  of: {
    cpu: 'CPU',
    memory: 'Mémoire',
    storage: 'Stockage',
    gpu: 'GPU',
    workspaces: 'Espaces en marche',
    network: 'Trafic',
  },
  noHistory:
    'Indiquez dans les paramètres d’observabilité un Prometheus qui collecte les serveurs d’API pour voir l’évolution.',
  configureSettings: 'Configurer l’observabilité',
  nothingYet: 'Rien de mesuré pour l’instant.',
  nodes: 'Nœuds',
  noNodes: 'Aucun nœud de travail ne dit ce qu’il utilise',
  noNodesBody:
    'Activez la collecte d’utilisation (agent.usage) dans la configuration du nœud de travail pour recevoir les métriques dans la minute.',
  busiest: 'Espaces les plus actifs',
  noneRunning: 'Aucun espace ne tourne.',
  storageVolumes: 'Stockage des volumes',
  volumeFilter: 'Filtrer les volumes',
  allVolumes: 'Tous',
  highVolumes: '≥ 70 %',
  noVolumes: 'Aucune utilisation de volume mesurée pour l’instant.',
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
        workspace_metrics: 'Métriques par espace de travail et par volume',
      },
    },
    hints: {
      observability: {
        prometheus_url:
          'Un Prometheus qui collecte les serveurs d’API, p. ex. http://idekube-prometheus:9090 ; le chart indique celui qu’il déploie. Vide ne montre que l’utilisation actuelle.',
        volume_full_percent: 'En pour cent ; 0 ne prévient personne.',
        workspace_metrics:
          'Émettre des séries par UUID d’espace de travail et de volume sur /metrics. Désactivé par défaut pour limiter la cardinalité Prometheus ; les agrégats par nœud de travail, équipe et hôte sont toujours émis.',
      },
    },
  },
}
