export default {
  title: 'Sauvegardes',
  description: 'Les sauvegardes de la base de données, vers le stockage objet.',
  nav: { backups: 'Sauvegardes' },
  hint: 'Toutes les tables, en un instantané, compressées, vers le stockage objet ; conservées selon la politique de rétention.',
  now: 'Sauvegarder maintenant',
  taking: 'Une sauvegarde est en cours.',
  when: 'Prise le',
  size: 'Taille',
  tables: '{n} tables',
  status: { running: 'En cours', done: 'Faite', failed: 'Échouée', pruned: 'Supprimée' },
  download: 'Télécharger',
  copyRestore: 'Copier la commande de restauration',
  restoreCopied: 'Commande de restauration copiée',
  objectStorageUnset:
    'Aucun stockage objet n’est configuré. Configurez un stockage objet avant d’effectuer une sauvegarde.',
  configureStorage: 'Configurer le stockage objet',
  none: 'Aucune sauvegarde',
  noneBody: 'Indiquez un stockage objet, puis sauvegardez maintenant ou attendez la prochaine.',
  scheduleTitle: 'Planification',
  scheduleActive: '{schedule} ({timezone})',
  scheduleOff: 'Désactivée',
  nextRuns: 'Prochaines exécutions planifiées',
  configureSchedule: 'Configurer la politique',
  restoreTitle: 'Restauration',
  restoreHint:
    'Restaurez avec la même version de la plateforme, services arrêtés : cela remplace toute la base de données. La même clé secrète doit être configurée pour relire les données chiffrées.',
  audit: { take: 'A demandé une sauvegarde', download: 'A téléchargé une sauvegarde' },
  settings: {
    sections: { backup: 'Sauvegardes' },
    fields: {
      backup: {
        schedule_preset: 'Planification',
        schedule: 'Expression de calendrier',
        timezone: 'Fuseau horaire',
        retention: 'Politique de rétention',
        Retention: {
          keep_last: 'Garder les dernières',
          keep_hourly: 'Garder par heure',
          keep_daily: 'Garder par jour',
          keep_weekly: 'Garder par semaine',
          keep_monthly: 'Garder par mois',
          keep_yearly: 'Garder par année',
        },
      },
    },
    hints: {
      backup: {
        schedule_preset: 'Quand les sauvegardes automatiques sont déclenchées.',
        schedule:
          'Syntaxe systemd OnCalendar, p. ex. 02:00, *:0/15, mon..fri 03:30, sat 04:00 ou *-*-01 00:00.',
        timezone:
          'Fuseau horaire IANA utilisé pour la planification et la rétention, p. ex. UTC ou Europe/Paris.',
        retention:
          'Politique de rétention évaluée du plus récent au plus ancien (dernières → heure → jour → semaine → mois → année). Les périodes vides ne consomment pas de quota ; tout à zéro conserve tout.',
        Retention: {
          keep_last: 'Toujours conserver ce nombre de sauvegardes les plus récentes.',
          keep_hourly: 'Conserver la dernière sauvegarde restante pour autant d’heures distinctes.',
          keep_daily: 'Conserver la dernière sauvegarde restante pour autant de jours distincts.',
          keep_weekly:
            'Conserver la dernière sauvegarde restante pour autant de semaines ISO distinctes (lundi en premier).',
          keep_monthly:
            'Conserver la dernière sauvegarde restante pour autant de mois civils distincts.',
          keep_yearly:
            'Conserver la dernière sauvegarde restante pour autant d’années civiles distinctes.',
        },
      },
    },
    options: {
      backup: {
        schedule_preset: {
          off: 'Désactivée',
          hourly: 'Toutes les heures (*:00)',
          daily: 'Tous les jours (00:00)',
          weekly: 'Toutes les semaines (lun. 00:00)',
          monthly: 'Tous les mois (1er 00:00)',
          custom: 'Expression OnCalendar personnalisée',
        },
      },
    },
  },
}
