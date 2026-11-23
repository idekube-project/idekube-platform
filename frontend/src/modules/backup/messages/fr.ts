export default {
  title: 'Sauvegardes',
  description: 'Les sauvegardes de la base de données, vers le stockage objet.',
  nav: { backups: 'Sauvegardes' },
  hint: 'Toutes les tables, en un instantané, compressées, vers le stockage objet ; les dernières sont gardées comme le disent les paramètres.',
  now: 'Sauvegarder maintenant',
  taking: 'Une sauvegarde est en cours.',
  when: 'Prise le',
  size: 'Taille',
  tables: '{n} tables',
  status: { running: 'En cours', done: 'Faite', failed: 'Échouée', pruned: 'Supprimée' },
  download: 'Télécharger',
  none: 'Aucune sauvegarde',
  noneBody: 'Indiquez un stockage objet, puis sauvegardez maintenant ou attendez la prochaine.',
  restoreTitle: 'Restauration',
  restoreHint:
    'Restaurez dans la base de la version qui a pris la sauvegarde, serveurs d’API arrêtés, depuis un pod de la plateforme : elle remplace ce que la base contient. La même clé secrète doit être réglée, car ce qu’elle a scellé revient tel quel.',
  audit: { take: 'A demandé une sauvegarde' },
  settings: {
    sections: { backup: 'Sauvegardes' },
    fields: { backup: { every_hours: 'Sauvegarder toutes les', keep: 'Sauvegardes gardées' } },
    hints: { backup: { every_hours: '0 n’en prend aucune de lui-même.' } },
  },
}
