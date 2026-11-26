export default {
  title: 'Backups',
  description: 'Backups of the database, to the object store.',
  nav: { backups: 'Backups' },
  hint: 'Every table, in one snapshot, compressed, to the object store; retained according to the backup policy.',
  now: 'Back up now',
  taking: 'A backup is being taken.',
  when: 'Taken',
  size: 'Size',
  tables: '{n} tables',
  status: { running: 'Being taken', done: 'Done', failed: 'Failed', pruned: 'Removed' },
  download: 'Download',
  none: 'No backup yet',
  noneBody: 'Set an object store, then back up now or wait for the schedule.',
  scheduleTitle: 'Schedule',
  scheduleActive: '{schedule} ({timezone})',
  scheduleOff: 'Off',
  nextRuns: 'Upcoming scheduled runs',
  configureSchedule: 'Configure policy',
  restoreTitle: 'Restoring',
  restoreHint:
    'Restore into the database of the release that took the backup, with the API servers stopped, from a pod of the platform: it replaces what the database holds. The same secret key must be set, since what it sealed is restored as it was.',
  audit: { take: 'Asked for a backup' },
  settings: {
    sections: { backup: 'Backups' },
    fields: {
      backup: {
        schedule_preset: 'Schedule',
        schedule: 'Calendar schedule',
        timezone: 'Time zone',
        retention: 'Retention policy',
        Retention: {
          keep_last: 'Keep last',
          keep_hourly: 'Keep hourly',
          keep_daily: 'Keep daily',
          keep_weekly: 'Keep weekly',
          keep_monthly: 'Keep monthly',
          keep_yearly: 'Keep yearly',
        },
      },
    },
    hints: {
      backup: {
        schedule_preset: 'When automatic database backups are triggered.',
        schedule:
          'Proxmox / systemd OnCalendar syntax, e.g. 02:00, *:0/15, mon..fri 03:30, sat 04:00, or *-*-01 00:00.',
        timezone:
          'IANA time zone used for both the schedule and retention buckets, e.g. UTC or Asia/Shanghai.',
        retention:
          'Proxmox-style prune policy evaluated newest-first (last → hourly → daily → weekly → monthly → yearly). Empty buckets do not consume quota; all zeros keeps every backup.',
        Retention: {
          keep_last: 'Always keep this many of the most recent backups.',
          keep_hourly: 'Keep the newest remaining backup in this many distinct hours.',
          keep_daily: 'Keep the newest remaining backup in this many distinct days.',
          keep_weekly:
            'Keep the newest remaining backup in this many distinct ISO weeks (Monday start).',
          keep_monthly: 'Keep the newest remaining backup in this many distinct calendar months.',
          keep_yearly: 'Keep the newest remaining backup in this many distinct calendar years.',
        },
      },
    },
    options: {
      backup: {
        schedule_preset: {
          off: 'Disabled',
          hourly: 'Hourly (*:00)',
          daily: 'Daily (00:00)',
          weekly: 'Weekly (Mon 00:00)',
          monthly: 'Monthly (1st 00:00)',
          custom: 'Custom OnCalendar expression',
        },
      },
    },
  },
}
