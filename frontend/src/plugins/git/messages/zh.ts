export default {
  title: 'Git',
  description: '把仓库克隆进工作空间，并让 git 使用用户在 GitHub、GitLab、Gitea 等平台上的账号。',
  tabs: { git: 'Git' },
  accounts: 'Git 账号',
  accountsHint: '工作空间里的 git 用它们拉取和推送。',
  connect: '连接 {provider}',
  addToken: '添加令牌',
  add: '添加',
  none: '还没有连接任何账号。',
  through: '通过 {provider} 连接',
  token: '令牌',
  personalOnly:
    '只有个人团队里的工作空间会使用你的账号；团队的工作空间可能被其他人打开，只能克隆公开仓库。',
  host: '主机',
  hostHint: 'Git 主机的地址，例如 https://git.example.org。',
  username: '用户名',
  tokenLabel: '令牌',
  tokenHint: '可以读写仓库的个人访问令牌。',
  tokenAdded: '令牌已添加。',
  connected: '你的 {provider} 账号已连接。',
  removed: '{host} 的账号已移除。',
  removeTitle: '移除 {host} 的账号？',
  removeBody: '工作空间会立即停止使用它。',
  repositories: '仓库',
  repositoriesHint: '工作空间第一次启动时克隆到主目录，模板自带的仓库之外再加上这些。',
  find: '查找仓库',
  noneFound: '没有匹配的仓库。',
  url: '仓库地址',
  ref: '分支或标签',
  dir: '目录',
  addByURL: '按地址添加',
  clonedOnce: '在工作空间第一次启动时克隆；之后的改动会保留。',
  errors: {
    connection_expired: '连接已过期，请重新开始。',
    provider_failed: 'Git 主机没有按预期应答，请稍后再试。',
    not_listable: '只有通过平台连接的账号才能列出仓库。',
  },
  audit: { connect: '连接 Git 账号', disconnect: '断开 Git 账号' },
  settings: {
    sections: {
      git: 'Git',
    },
    fields: {
      git: {
        providers: 'Git 托管平台',
        Provider: {
          name: '名称',
          kind: '类型',
          title: '显示名称',
          base_url: '地址',
          client_id: '客户端 ID',
          client_secret: '客户端密钥',
        },
      },
    },
    hints: {
      git: {
        providers: '用户在这些平台上关联账号；注册时回调地址填写 <external_url>/v1/git/callback。',
        Provider: {
          title: '留空则显示名称。',
          base_url: '例如 https://github.com 或 https://gitlab.example.org。',
        },
      },
    },
    options: {
      git: {
        Provider: {
          kind: {
            github: 'GitHub',
            gitlab: 'GitLab',
            gitea: 'Gitea',
          },
        },
      },
    },
  },
}
