export default {
  title: '备份',
  description: '把数据库备份到对象存储。',
  nav: { backups: '备份' },
  hint: '在同一快照中导出所有数据表，压缩后存入对象存储；按备份策略自动清理旧备份。',
  now: '立即备份',
  taking: '正在备份。',
  when: '备份时间',
  size: '大小',
  tables: '{n} 张表',
  status: { running: '备份中', done: '完成', failed: '失败', pruned: '已清理' },
  download: '下载',
  copyRestore: '复制恢复命令',
  restoreCopied: '已复制恢复命令',
  objectStorageUnset: '尚未配置对象存储。请先配置对象存储，再执行数据库备份。',
  configureStorage: '配置对象存储',
  none: '还没有备份',
  noneBody: '配置对象存储后，可以立即备份，或等待定时备份。',
  scheduleTitle: '定时计划',
  scheduleActive: '{schedule}（{timezone}）',
  scheduleOff: '已关闭',
  nextRuns: '即将执行的计划时间',
  configureSchedule: '配置策略',
  restoreTitle: '恢复',
  restoreHint:
    '恢复时请使用产生该备份的同一版本，先停止平台服务再执行下面的命令：它会替换数据库中的全部内容。必须配置相同的加密密钥，以便还原加密存储的数据。',
  audit: { take: '发起备份', download: '下载备份' },
  settings: {
    sections: { backup: '备份' },
    fields: {
      backup: {
        schedule_preset: '触发计划',
        schedule: '自定义日历表达式',
        timezone: '时区',
        retention: '保留策略',
        Retention: {
          keep_last: '保留最近份数',
          keep_hourly: '按小时保留',
          keep_daily: '按天保留',
          keep_weekly: '按周保留',
          keep_monthly: '按月保留',
          keep_yearly: '按年保留',
        },
      },
    },
    hints: {
      backup: {
        schedule_preset: '自动触发数据库备份的计划。',
        schedule:
          'systemd OnCalendar 日历语法，例如 02:00、*:0/15、mon..fri 03:30、sat 04:00 或 *-*-01 00:00。',
        timezone: '用于触发计划和保留时间桶的 IANA 时区，例如 UTC 或 Asia/Shanghai。',
        retention:
          '按最新优先依次计算的保留策略（最近 → 小时 → 天 → 周 → 月 → 年）。没有备份的时间段不占名额；全为 0 时保留所有备份。',
        Retention: {
          keep_last: '始终保留最新的若干份备份。',
          keep_hourly: '在包含备份的不同小时中，各保留最新一份剩余备份。',
          keep_daily: '在包含备份的不同日期中，各保留最新一份剩余备份。',
          keep_weekly: '在包含备份的不同 ISO 周（周一开始）中，各保留最新一份剩余备份。',
          keep_monthly: '在包含备份的不同自然月中，各保留最新一份剩余备份。',
          keep_yearly: '在包含备份的不同自然年中，各保留最新一份剩余备份。',
        },
      },
    },
    options: {
      backup: {
        schedule_preset: {
          off: '关闭',
          hourly: '每小时（*:00）',
          daily: '每天（00:00）',
          weekly: '每周（周一 00:00）',
          monthly: '每月（1 日 00:00）',
          custom: '自定义 OnCalendar 表达式',
        },
      },
    },
  },
}
