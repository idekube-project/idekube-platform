export default {
  title: 'Grappes',
  description:
    'Fait tourner plusieurs espaces comme les nœuds d’une grappe, planifiés tous ensemble ou pas du tout, qui se joignent par leur nom et par ssh.',
  nav: { clusters: 'Grappes' },
  create: 'Créer une grappe',
  created: 'Grappe « {name} » créée',
  edit: 'Modifier {name}',
  saved: 'Grappe « {name} » mise à jour',
  size: 'Nœuds',
  sizeHint:
    'Chaque nœud est un espace du modèle. Tous tournent sur un même worker, planifiés ensemble ou pas du tout.',
  perNode: 'Chaque nœud',
  shared: 'Volume partagé',
  sharedHint: 'Monté par chaque nœud, par exemple pour les données qu’ils traitent ensemble.',
  noShared: 'Aucun',
  nodes: 'Nœuds',
  node: 'node-{rank}',
  nodeOf: '{cluster} · node-{rank}',
  member:
    'Cet espace est le node-{rank} de la grappe « {cluster} » : il démarre, s’arrête et disparaît avec elle.',
  open: 'Ouvrir la grappe',
  started: 'La grappe « {name} » démarre',
  stopped: 'La grappe « {name} » s’arrête',
  deleted: 'Grappe « {name} » supprimée',
  deleteTitle: 'Supprimer la grappe « {name} » ?',
  deleteBody:
    'Chaque nœud et son volume personnel sont supprimés. Le volume partagé est conservé. C’est irréversible.',
  restartNote: 'Ses nœuds tournent : ils redémarrent, ensemble, pour en tenir compte.',
  reason: {
    unschedulable: 'Arrêtée : le worker n’a pas eu la place pour tous les nœuds à temps.',
    idle: 'Arrêtée : aucun nœud n’a servi pendant son délai d’inactivité.',
    node: 'Arrêtée : la plateforme a arrêté l’un de ses nœuds.',
  },
  emptyTitle: 'Aucune grappe pour l’instant',
  emptyBody:
    'Une grappe fait tourner plusieurs espaces ensemble, qui se joignent en node-0, node-1… par ssh.',
  audit: {
    create: 'A créé une grappe',
    update: 'A changé le volume partagé d’une grappe',
    start: 'A démarré une grappe',
    stop: 'A arrêté une grappe',
    delete: 'A supprimé une grappe',
  },
  errors: {
    cluster_member:
      'Cet espace est un nœud d’une grappe : démarrez, arrêtez, modifiez ou supprimez la grappe.',
  },
  notices: {
    unschedulable: {
      label: 'Une grappe arrêtée faute de place',
      title: 'Votre grappe {name} a été arrêtée : pas de place',
      body: 'Votre grappe {name} a été arrêtée car son worker n’a pas eu la place pour tous ses nœuds à temps. Redémarrez-la plus tard, ou réduisez-la.',
    },
    idle: {
      label: 'Une grappe arrêtée faute d’utilisation',
      title: 'Votre grappe {name} a été arrêtée',
      body: 'Votre grappe {name} a été arrêtée car aucun de ses nœuds n’a servi depuis un moment. Redémarrez-la quand vous en avez besoin.',
    },
  },
  phase: { unschedulable: 'Non planifiable' },
  settings: {
    sections: { cluster: 'Grappes' },
    fields: { cluster: { max_size: 'Nœuds au plus', start_timeout_s: 'Délai de démarrage' } },
    hints: {
      cluster: {
        start_timeout_s:
          'Une grappe dont les nœuds ne tournent pas tous d’ici là est arrêtée en entier.',
      },
    },
  },
}
