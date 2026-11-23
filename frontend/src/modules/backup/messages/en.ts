export default {
  title: 'Backups',
  description: 'Backups of the database, to the object store.',
  nav: { backups: 'Backups' },
  hint: 'Every table, in one snapshot, compressed, to the object store; the latest are kept as the settings say.',
  now: 'Back up now',
  taking: 'A backup is being taken.',
  when: 'Taken',
  size: 'Size',
  tables: '{n} tables',
  status: { running: 'Being taken', done: 'Done', failed: 'Failed', pruned: 'Removed' },
  download: 'Download',
  none: 'No backup yet',
  noneBody: 'Set an object store, then back up now or wait for the schedule.',
  restoreTitle: 'Restoring',
  restoreHint:
    'Restore into the database of the release that took the backup, with the API servers stopped, from a pod of the platform: it replaces what the database holds. The same secret key must be set, since what it sealed is restored as it was.',
  audit: { take: 'Asked for a backup' },
  settings: {
    sections: { backup: 'Backups' },
    fields: { backup: { every_hours: 'Back up every', keep: 'Backups to keep' } },
    hints: { backup: { every_hours: '0 takes none on its own.' } },
  },
}
