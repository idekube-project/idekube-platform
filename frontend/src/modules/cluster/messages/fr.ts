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
    'Chaque nœud est un espace issu de ce modèle. Tous les nœuds démarrent ensemble ou pas du tout.',
  sizeHintMax:
    'Chaque nœud est un espace issu de ce modèle ({max} nœuds au plus). Tous les nœuds démarrent ensemble ou pas du tout.',
  perNode: 'Chaque nœud',
  shared: 'Volumes partagés',
  sharedHint:
    'Volumes que chaque nœud monte, par exemple pour les données qu’ils traitent ensemble ; seuls les volumes partageables le peuvent.',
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
    'Chaque nœud et son volume personnel sont supprimés. Les volumes partagés sont conservés. C’est irréversible.',
  growHint:
    'Ajoute {count} nœud(s) faits comme node-0 ; les autres continuent de tourner tels quels.',
  shrinkHint:
    'Retire {nodes} avec leurs volumes personnels ; les autres continuent de tourner tels quels.',
  shrinkTitle: 'Retirer des nœuds de {name} ?',
  shrinkBody:
    '{nodes} et leurs volumes personnels sont supprimés. Les autres nœuds continuent de tourner. Cette action est irréversible.',
  storageHint:
    'Chaque nœud reçoit un volume personnel de cette taille ; ceux ajoutés plus tard, un comme celui de node-0.',
  variablesHint:
    'Définies sur chaque nœud, et sur ceux ajoutés plus tard. Les terminaux et sessions SSH ouverts ensuite les voient.',
  restartNote: 'Ses nœuds tournent : ils redémarrent, ensemble, pour en tenir compte.',
  reason: {
    unschedulable: 'Arrêtée : la capacité disponible n’a pas suffi pour tous les nœuds à temps.',
    idle: 'Arrêtée : aucun nœud n’a servi pendant son délai d’inactivité.',
    node: 'Arrêtée : la plateforme a arrêté l’un de ses nœuds.',
  },
  emptyTitle: 'Aucune grappe pour l’instant',
  emptyBody:
    'Une grappe fait tourner plusieurs espaces ensemble, qui se joignent en node-0, node-1… par ssh.',
  audit: {
    create: 'A créé une grappe',
    update: 'A modifié une grappe',
    start: 'A démarré une grappe',
    stop: 'A arrêté une grappe',
    delete: 'A supprimé une grappe',
  },
  notices: {
    unschedulable: {
      label: 'Une grappe arrêtée faute de place',
      title: 'Votre grappe {name} a été arrêtée : pas de place',
      body: 'Votre grappe {name} a été arrêtée faute de capacité disponible pour tous ses nœuds à temps. Redémarrez-la plus tard, ou réduisez-la.',
    },
    idle: {
      label: 'Une grappe arrêtée faute d’utilisation',
      title: 'Votre grappe {name} a été arrêtée',
      body: 'Votre grappe {name} a été arrêtée car aucun de ses nœuds n’a servi depuis un moment. Redémarrez-la quand vous en avez besoin.',
    },
  },
  phase: { unschedulable: 'Non planifiable', degraded: 'Dégradée' },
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
