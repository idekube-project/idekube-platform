export default {
  title: '可观测性',
  description: '工作空间、存储卷和节点当前及历史的资源用量。',
  nav: { usage: '用量' },
  overTime: '历史趋势',
  measure: '指标',
  span: '时间范围',
  of: { cpu: 'CPU', memory: '内存', workspaces: '运行中的工作空间', network: '网络流量' },
  noHistory: '在可观测性设置中填写一个抓取 API 服务器指标的 Prometheus，即可查看历史趋势。',
  nothingYet: '还没有测量数据。',
  nodes: '节点',
  noNodes: '还没有工作节点上报用量',
  noNodesBody: '工作节点的 chart 允许 agent 读取 kubelet 数据（agent.usage）后，一分钟内即会上报。',
  busiest: '资源占用最多的工作空间',
  noneRunning: '没有运行中的工作空间。',
  fullest: '最满的存储卷',
  noneFull: '没有使用超过 70% 的存储卷。',
  used: '已用',
  usingNow: '当前用量',
  traffic: '接收 {rx}，发送 {tx}',
  errors: {
    prometheus_unset: '没有配置保存历史数据的 Prometheus。',
    prometheus_unreachable: 'Prometheus 没有正常应答：{message}',
  },
  notices: {
    volume_full: {
      label: '存储卷即将写满',
      title: '存储卷 {name} 已用 {percent}%',
      body: '存储卷 {name} 已使用 {used}，容量为 {size}。请在写满之前清理空间或扩容：写满后写入会失败。',
    },
  },
  settings: {
    sections: { observability: '可观测性' },
    fields: {
      observability: {
        prometheus_url: 'Prometheus',
        volume_full_percent: '存储卷用量达到多少时提醒',
      },
    },
    hints: {
      observability: {
        prometheus_url:
          '一个抓取 API 服务器指标的 Prometheus，例如 http://idekube-prometheus:9090；chart 会自动填写它部署的那个。留空则只显示当前用量。',
        volume_full_percent: '百分比；0 表示不提醒。',
      },
    },
  },
}
