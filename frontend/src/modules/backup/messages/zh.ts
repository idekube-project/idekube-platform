export default {
  title: '备份',
  description: '把数据库备份到对象存储。',
  nav: { backups: '备份' },
  hint: '在同一快照中导出所有数据表，压缩后存入对象存储；按设置保留最近的若干份。',
  now: '立即备份',
  taking: '正在备份。',
  when: '备份时间',
  size: '大小',
  tables: '{n} 张表',
  status: { running: '备份中', done: '完成', failed: '失败', pruned: '已清理' },
  download: '下载',
  none: '还没有备份',
  noneBody: '配置对象存储后，可以立即备份，或等待定时备份。',
  restoreTitle: '恢复',
  restoreHint:
    '恢复时使用产生该备份的同一版本，先停止 API 服务器，在平台的 pod 中执行下面的命令：它会替换数据库中的全部内容。必须使用同一个 secret key，因为加密存储的数据会原样恢复。',
  audit: { take: '发起备份' },
  settings: {
    sections: { backup: '备份' },
    fields: { backup: { every_hours: '备份间隔', keep: '保留份数' } },
    hints: { backup: { every_hours: '0 表示不自动备份。' } },
  },
}
