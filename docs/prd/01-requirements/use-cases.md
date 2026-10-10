# 用例

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 用例 |
| 状态 | Draft |
| 版本 | 0.3.4 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [system-prd.md](system-prd.md)（角色定义）, [functional-requirements.md](functional-requirements.md), [non-functional-requirements.md](non-functional-requirements.md) |

> 用例格式：ID、名称、主角色、前置条件、主流程、备选/异常流、后置条件、关联 FR/NFR。角色 ID 见 system-prd.md §2。
> 0.3.4 变更：Shard 成为 Cluster 的统一分区单元（ADR-0018）——改写 UC-003（注册时指定 `default` Shard 的作用域、Agent 按 Shard 部署与主备、新增 Shard 的完整流程）、UC-014（失联与处置按 Shard）、UC-017（Provider 作用域与本地选主能力）、UC-018（按 Shard 升级 Agent）；新增 UC-026（Shard 排空、退役与丢失处置）。
> 0.3.3 变更：UC-015 主角色扩展为可委派的 R-PUA；新增 UC-024（HR 经 IdP 组获得平台用户管理员）、UC-025（运维以附加角色/平台角色管理工作空间）（ADR-0017）。

---

## UC-001 平台初始化部署并配置首个 IdP

- **主角色**：R-PA
- **前置条件**：已有 K8s 集群（或 Docker 主机）、PostgreSQL、S3 兼容存储、域名 `idekube.example.com` 与通配 `*.ws.idekube.example.com`。
- **主流程**：
  1. 管理员编写 `values.yaml`（数据库 DSN、域名、bootstrap admin 的本地账号、对象存储）并 `helm install idekube-platform`。
  2. 控制面启动，校验配置（FR-ADM-001），执行迁移（FR-ADM-007），创建 bootstrap admin。
  3. 管理员用本地账号登录控制台，进入"身份源"，添加 OIDC IdP（issuer、clientId、clientSecret、`linkByEmail`、`allowedEmailDomains`）。
  4. 系统校验 OIDC discovery 可达，保存并启用（FR-IAM-001）。
  5. 登录页出现"使用 公司 SSO 登录"按钮。
- **异常流**：
  - 3a. OIDC discovery 不可达 → 保存为 `enabled: false` 并提示错误；不影响已有登录方式。
  - 2a. 数据库不可达 → 进程退出码非 0，日志指明 DSN 问题；`/readyz` 失败。
- **后置条件**：平台可用，至少一个外部 IdP 启用。
- **关联**：FR-ADM-001, FR-ADM-007, FR-IAM-001, FR-IAM-006, NFR-OPS-001, NFR-OPS-002

## UC-002 用户首次通过 OIDC 登录（JIT 供应）

- **主角色**：R-DEV
- **前置条件**：UC-001 完成；用户在企业 IdP 中存在。
- **主流程**：
  1. 用户访问控制台，点击 SSO 登录；系统生成 `state`/`nonce`/PKCE 并重定向到 IdP。
  2. IdP 认证后回调；系统校验 ID token，提取 `sub`、`email`、`email_verified`、`name`、`groups`。
  3. 无匹配 Identity；`email` 域在白名单内且 `allowSignup: true` → 创建 User（`ACTIVE`）、Identity、个人 Team（FR-TEN-007）。
  4. 若配置了组映射（FR-IAM-009），按本次 IdP 返回的 groups 单向同步该 IdP 的 `IDP_MAPPING` 成员身份（`MANUAL` 成员身份不受影响）；同时以 IdP 返回值更新该 Identity 的属性。
  5. 签发会话 Cookie，重定向到控制台首页；记录审计 `auth.login.success`。
- **异常流**：
  - 3a. `email` 匹配已有 User 且 `linkByEmail: true` → 关联到该 User（FR-IAM-003），不新建。
  - 3b. 域不在白名单 → 返回 `IAM_SIGNUP_NOT_ALLOWED`，审计 `auth.login.denied`。
  - 2a. `state` 不匹配/过期 → 400，审计 `auth.login.failed`。
  - 3c. 用户为 `SUSPENDED`（含因 IdP 停用而挂起，FR-IAM-014）→ 403 `IAM_USER_SUSPENDED`，审计 `auth.login.denied`。
- **后置条件**：用户拥有会话与个人 Team。
- **关联**：FR-IAM-001, FR-IAM-003, FR-IAM-004, FR-IAM-007, FR-IAM-009, FR-IAM-013, FR-TEN-007

## UC-003 平台管理员注册 Runtime Cluster

- **主角色**：R-PA
- **前置条件**：目标 K8s 集群中已为 `default` Shard 准备好一个 namespace（由管理员随 Helm release 创建，或由集群所有者预建），平台对该 namespace 拥有安装文档列出的权限（NFR-SEC-011）；集群可出站访问控制面地址。
- **主流程**：
  1. 管理员在控制台"集群"中点击"添加"，填写 `name`、`providerType: kubernetes`、`region`、`labels`、`snapshotStoreId`、Cluster 级 Provider 配置（StorageClass 等），以及 `default` Shard 的 Provider 作用域（namespace，默认 `idekube-ws-default` [Assumption]）、工作空间域与 `gatewayMode: direct|tunnel`（FR-NET-011, FR-RT-014）。
  2. 系统创建 Cluster（`PENDING`）与其 `default` Shard，生成该 Shard 的一次性注册令牌（24 h 有效）、Gateway 服务凭据（仅展示一次）与 Helm 安装命令（含逐 Shard 前置清单：namespace、DNS、证书 SAN、SSH 入口、权限清单）。
  3. 管理员在目标集群该 namespace 中 `helm install idekube-agent --set token=...`（默认部署活跃 + 备用两个 Agent，可关闭备用，FR-RT-013）。
  4. Agent 启动并在 namespace 内本地选主；leader 用注册令牌调用 `Register`，获得长期 Agent 凭据（写入 namespace 内 Secret，备用只读）；上报 capabilities、配置摘要与容量（标明数据来源）。
  5. 控制面将 Cluster 置为 `ACTIVE`，`default` Shard 的 Agent 为 `CONNECTED`，Shard 显示备用是否在位；容量可见。
  6. 管理员按 Shard 的工作空间域配置通配 DNS 与证书，部署该 Shard 的 Gateway（A-011）；Gateway 以服务凭据连接控制面并开始接收该 Shard 的路由。
- **异常流**：
  - 1a. 填写的作用域已被同一 Cluster 的其他 Shard 使用 → `SCOPE_TAKEN`。
  - 4a. 令牌过期 → Agent 退出并打印错误；管理员可按 Shard 重新生成令牌（FR-RT-013）。
  - 4b. Agent 版本不兼容 → 注册被拒，Shard 显示 condition `IncompatibleAgent`，Cluster 健康为 `DEGRADED`。
  - 4c. 权限不足（安装自检或首次调用失败）→ Agent 上报 `ProviderUnavailable`（reason 指明缺失的权限与修复提示），Shard 保持 `PENDING` 连通性。
  - 4d. Agent 本地配置的作用域或 Cluster 级 Provider 配置与控制面不一致 → Shard condition `ConfigDrift`，Agent 拒绝服务。
  - 4e. leader 兑换令牌后、写入凭据前崩溃 → 令牌已用、凭据丢失；管理员按 Shard 重新生成令牌（runbook）。
  - 5a. Agent 随后断连 → 该 Shard `UNREACHABLE`（见 UC-014）。
  - 6a.（P2，MS-03，OQ-045）管理员为该 Cluster 增加第二个 Shard：填写新的 namespace（作用域）、工作空间域与 `gatewayMode` → 系统返回该 Shard 的 Agent 注册令牌、Gateway 凭据与 Helm 命令 → 管理员在新 namespace 中部署 Agent 与 Gateway；新工作空间在 Agent `CONNECTED` 的 Shard 间分配，已有工作空间的 Shard 绑定不变。
- **后置条件**：Cluster 可被调度。
- **关联**：FR-RT-003, FR-RT-013, FR-RT-014, FR-NET-011, NFR-SEC-011, ADR-0018

## UC-004 Team Owner 创建团队并邀请成员

- **主角色**：R-TO
- **主流程**：
  1. 用户创建 Team（`slug: platform-team`），成为 owner（FR-TEN-001）。
  2. owner 设置 Team 配额在平台上限内（`maxRunningWorkspaces: 20`）与默认 class（FR-TEN-006/008）。
  3. owner 邀请 `alice@example.com` 为 `member`、`bob` 为 `admin`。
  4. alice 已存在 → 立即成为成员；bob 不存在 → 生成待处理邀请，bob 首次登录后自动接受（P1）。
- **异常流**：
  - 1a. 平台策略禁止用户创建 Team → `403 TEAM_CREATION_DISABLED`。
  - 1b. `slug` 冲突 → `409`。
  - 3a. admin 试图将某人设为 owner → `403`（FR-TEN-003）。
- **关联**：FR-TEN-001, FR-TEN-002, FR-TEN-003, FR-TEN-005, FR-TEN-006, FR-TEN-008, FR-TEN-012, FR-ADM-003

## UC-005 开发者从仓库 URL 创建并打开工作空间（核心用例）

- **主角色**：R-DEV（Team member）
- **前置条件**：用户已登录；已授权 GitHub SCM 连接（FR-SCM-002）；Team 有配额；至少一个 `READY` Cluster。
- **主流程**：
  1. 用户在控制台粘贴 `https://github.com/acme/app/tree/feature-x` 并选择 Team `platform-team`，点击"创建"。
  2. API 解析上下文（FR-SCM-004）→ `{repo, ref: feature-x, refType: branch}`；校验 `workspace.create` 权限（FR-TEN-003）。
  3. 原子配额检查（FR-TEN-006, NFR-ISO-002）通过；创建 Workspace（`PENDING`），返回 `workspaceId`，控制台订阅状态流（FR-WS-010）。
  4. Controller 选择 Cluster（FR-RT-004）、创建 Volume（FR-STO-001）、调用 Provider `CreateInstance`（FR-RT-001）；状态 `PROVISIONING`。
  5. Provider 创建 Pod（注入 Supervisor，FR-RT-006），镜像拉取；Supervisor 启动并注册到控制面；状态 `INITIALIZING`。
  6. Supervisor 克隆仓库（注入 git 凭据），解析 `.idekube.yaml`（FR-WS-011），执行 `init` 任务，启动 IDE（FR-WS-015）。
  7. IDE 就绪探针通过 → `RUNNING`；控制台跳转该工作空间所绑定 Shard 的 IDE URL（如 `default` Shard 的 `https://<wsId>.ws.idekube.example.com`）；Gateway 校验会话（FR-NET-003）后转发到 Supervisor → IDE。
- **异常流**：
  - 3a. 配额超限 → `409 QUOTA_EXCEEDED{field: maxRunningWorkspaces}`。
  - 4a. 无可用集群 → `FAILED/reason=NoClusterAvailable`（FR-WS-018），用户可稍后重试。
  - 5a. 镜像拉取失败 → `FAILED/reason=ImagePullFailed`，附带镜像名与 registry 错误。
  - 6a. 仓库无权限 → `FAILED/reason=RepositoryAccessDenied`，提示重新授权。
  - 6b. `.idekube.yaml` 解析失败 → 以默认配置继续，`condition: ConfigWarning`。
  - 6c. `init` 任务失败 → 仍进入 `RUNNING` 但 `condition: InitTaskFailed`（用户可在 IDE 中查看日志；用户确认 OQ-017）。
  - 5b. `PROVISIONING` 超过 10 min → `FAILED/reason=ProvisioningTimeout`，清理实例（NFR-AVL-007）。
- **后置条件**：工作空间 `RUNNING`，审计 `workspace.create`、`workspace.start`、`workspace.access`。
- **关联**：FR-WS-001, FR-WS-007, FR-WS-010, FR-WS-011, FR-WS-015, FR-WS-018, FR-WS-020, FR-RT-001, FR-RT-004, FR-RT-006, FR-STO-001, FR-SCM-002, FR-SCM-004, FR-NET-001, FR-NET-003, NFR-PERF-001, NFR-ISO-002

## UC-006 开发者停止并重新启动工作空间

- **主角色**：R-DEV
- **主流程**：
  1. 用户点击"停止"；API 校验权限与状态（`RUNNING`），置 `STOPPING`（FR-WS-002, FR-WS-012）。
  2. Controller 调用 `StopInstance`；Supervisor 收到 SIGTERM，通知 IDE 保存、给任务 30 s 优雅退出。
  3. Provider 确认实例删除（卷保留）→ `STOPPED`。
  4. 次日用户点击"启动"：`STOPPED` → `PROVISIONING`（必须在所绑定 Shard，即卷所在的 Cluster 与 namespace，FR-RT-004）→ `INITIALIZING`（跳过克隆，执行 `command` 任务）→ `RUNNING`。
- **异常流**：
  - 1a. 状态为 `STOPPING` 时再次 `stop` → 幂等成功；`start` → `409 WORKSPACE_BUSY`。
  - 3a. 实例 2 min 内未终止 → 强制删除，`STOPPED` 并记录 `condition: ForcedStop`。
  - 4a. 所绑定 Shard 的 Agent `UNREACHABLE` → `start` 返回 `409 AGENT_UNAVAILABLE`，工作空间保持 `STOPPED`（0.3.4，ADR-0018）。
- **关联**：FR-WS-002, FR-WS-012, FR-RT-004, NFR-PERF-002, NFR-PERF-005, NFR-AVL-007

## UC-007 工作空间因无活动自动休眠

- **主角色**：系统（代表 R-TA 的策略）
- **主流程**：
  1. Supervisor 每 30 s 上报心跳，含 `lastActivity`（IDE 活动、SSH 会话、tunnel）。
  2. Controller 发现 `now - lastActivity > inactivityTimeout`（有效值；平台默认 2 h，可配置，OQ-012）→ 提前 5 min 通过 Notifier 在 IDE 弹出提醒（FR-OBS-008）。
  3. 到期仍无活动 → 自动执行停止流程（同 UC-006），`condition: AutoStopped/reason=Inactivity`。
- **异常流**：
  - 2a. 用户在提醒期间点击"保持运行" → 重置计时。
  - 1a. 心跳丢失但 Runtime 报告实例存在（网络问题）→ 标记 `Unreachable`，**不**按无活动停止，直到心跳恢复或运维策略触发（FR-WS-017）。
- **关联**：FR-WS-003, FR-WS-017, FR-OBS-008, FR-TEN-008, OQ-012

## UC-008 开发者创建快照并从快照创建新工作空间

- **主角色**：R-DEV
- **主流程**：
  1. 用户在 `RUNNING` 工作空间上点击"创建快照"，输入名称。
  2. Controller 调用 `ExecSnapshot`；Supervisor `sync` 后打包持久目录并上传 SnapshotStore（FR-STO-002）；Snapshot `CREATING` → `READY`。
  3. 用户在另一 Team 页面（同 Team）点击"从快照创建"，走 UC-005 流程，但 `INITIALIZING` 阶段改为 `RestoreVolume`。
- **异常流**：
  - 2a. 快照存储配额超限 → `409 QUOTA_EXCEEDED{field: maxSnapshotStorageGiB}`。
  - 2b. 上传失败 → Snapshot `FAILED`，可重试；工作空间不受影响。
- **关联**：FR-WS-005, FR-WS-001, FR-STO-002, FR-STO-004, FR-STO-005, NFR-PERF-005

## UC-009 开发者暴露端口并分享给团队

- **主角色**：R-DEV
- **主流程**：
  1. 工作空间内应用监听 3000；Supervisor 自动发现并上报；IDE 内弹出"端口 3000 已打开"。
  2. 用户将可见性设为 `team`（FR-WS-009）。
  3. 同事访问 `https://3000-<wsId>.ws.idekube.example.com`，Gateway 校验其为同 Team 成员（FR-NET-003）后转发。
- **异常流**：
  - 2a. 控制台不提供 `public` 选项；API 请求携带非法可见性 → `400 INVALID_ARGUMENT`（平台不提供匿名公开端口，C-016）。
  - 3a. 非 Team 成员访问 → `403`，审计 `workspace.access.denied`。
  - 3b. 未登录用户（或外部服务回调）访问 → 浏览器 302 到控制台登录，非浏览器 401；Gateway 不向实例转发。
- **关联**：FR-WS-009, FR-NET-001, FR-NET-003, FR-NET-004, C-016

## UC-010 开发者通过 SSH / CLI 接入工作空间

- **主角色**：R-DEV
- **主流程**：
  1. 用户在设置中添加 SSH 公钥（FR-IAM-011）。
  2. `ssh <wsId>@<该工作空间 Shard 的 SSH 入口> -p 2222`（如 `ssh.idekube.example.com`；CLI 与控制台从 API 获取入口，FR-NET-005）；Gateway 根据用户名查找工作空间、验证公钥归属的用户是否有 `workspace.access`（FR-NET-005）。
  3. Gateway 将连接转发到 Supervisor 内置 SSH 服务；会话计入活动（FR-WS-003）。
  4. 或使用 `idekube ws ssh <wsId>` / `idekube port-forward <wsId> 5432:5432`（FR-NET-006），CLI 用 PAT 认证（FR-IAM-005）。
- **异常流**：
  - 2a. 工作空间 `STOPPED` → Gateway 返回 banner "workspace is stopped"，断开（P1：自动触发启动并等待）。
  - 2b. 公钥不匹配 → 拒绝，审计。
- **关联**：FR-IAM-005, FR-IAM-011, FR-NET-005, FR-NET-006, FR-WS-003

## UC-011 Team Admin 设置配额与配额超限行为

- **主角色**：R-TA / R-TO
- **主流程**：
  1. owner 将 `maxRunningPerUser` 设为 2。
  2. alice 已有 2 个 `RUNNING`，启动第 3 个 → `409 QUOTA_EXCEEDED{field: maxRunningPerUser, limit: 2, current: 2}`。
  3. alice 停止一个后再启动 → 成功。
  4. 100 个并发创建请求在 `maxWorkspaces: 50` 下仅 50 个成功（NFR-ISO-002）。
- **异常流**：
  - 1a. 设置值超过平台上限 → `400 QUOTA_EXCEEDS_PLATFORM_LIMIT`。
  - 1b. 降低配额低于当前用量 → 允许保存，但新建/启动被拒直到降到配额内（不强制停止）[Assumption]。
- **关联**：FR-TEN-006, FR-TEN-003, FR-ADM-003, NFR-ISO-002

## UC-012 审计员查询并导出审计日志

- **主角色**：R-PAU / R-TAU
- **主流程**：
  1. Team auditor 打开"审计"页面，按时间范围与 `action: workspace.*` 过滤（FR-OBS-006）。
  2. 系统仅返回该 Team 的事件（NFR-ISO-001）。
  3. 导出 JSONL；审计本身产生 `audit.export` 事件。
- **异常流**：
  - 1a. Team auditor 请求其他 Team → `403`。
- **关联**：FR-OBS-001, FR-OBS-006, FR-TEN-003, NFR-OBS-003

## UC-013 接入 LDAP 作为第二身份源并关联已有用户

- **主角色**：R-PA
- **主流程**：
  1. 管理员添加 `type: ldap` IdP（插件），配置 bind DN、user search base、属性映射（`mail` → email）、`linkByEmail: true`。
  2. 已通过 OIDC 登录过的 alice 用 LDAP 登录；系统发现 `mail` 与现有 User 邮箱一致 → 关联为第二个 Identity（FR-IAM-003）。
  3. alice 设置页面显示两个已关联身份，可解绑其一。
- **异常流**：
  - 2a. `linkByEmail: false` → 创建新 User（可能造成重复账号，控制台给出警告）。
  - 1a. LDAP 插件为外部进程且不可达 → IdP 显示 `unhealthy`，登录页隐藏该入口，其他 IdP 不受影响（FR-PLG-005）。
- **关联**：FR-IAM-001, FR-IAM-002, FR-IAM-003, FR-PLG-003, FR-PLG-005

## UC-014 Shard 的 Agent 失联时的系统行为与运维处置

- **主角色**：系统 / R-PA / R-DEV
- **主流程**：
  1. 某 Shard 的活跃 Agent 心跳中断 > 60 s → 该 Shard 的 Agent 连通性为 `UNREACHABLE`；该 Shard 上所有工作空间获得 `condition: AgentUnreachable`，`phase` 不变（NFR-AVL-003）；Cluster 健康显示 `DEGRADED`（全部 Shard 失联时为 `UNREACHABLE`），conditions 指明是哪个 Shard。
  2. 调度器不再选择该 Shard；用户对其上工作空间的 `start` 返回 `AGENT_UNAVAILABLE`；`stop`：MS-01 拒绝（`AGENT_UNAVAILABLE`），MS-02 接受并排队（`desiredState=STOPPED`，该 Shard 的 Agent 重连对账后执行）（用户确认 OQ-020，FR-WS-021）；同 Cluster 其他 Shard 的工作空间照常启停。
  3. Gateway `direct` 模式下若网络仍通，IDE 继续可用；`tunnel` 模式下不可用。
  4. 该 Shard 的 Agent 重连（或备用接管，NFR-AVL-008）→ 本 Shard 全量对账（FR-RT-008），差异修正，条件清除。
- **异常流**：
  - 1a. 只是活跃 Agent 进程失效且开启了备用 → 备用在 NFR-AVL-008 时限内接管，用户不感知 `AgentUnreachable`（或只短暂出现）。
  - 4a. 该 Shard 永久丢失（例如 namespace 被回收）→ 运维对该 Shard 执行强制退役（UC-026），只影响该 Shard；全部 Shard 失联 > 24 h [Assumption] → 运维可将整个 Cluster 标记 `DECOMMISSIONED`，其上工作空间置 `FAILED/reason=ClusterLost`，仅归档快照可恢复到其他集群。
- **关联**：FR-RT-003, FR-RT-008, FR-RT-012, FR-RT-013, FR-WS-021, FR-NET-010, NFR-AVL-002, NFR-AVL-003, NFR-AVL-008, ADR-0018

## UC-015 平台管理员（或平台用户管理员）挂起用户

- **主角色**：R-PA / R-PUA
- **主流程**：
  1. 管理员（`platform-admin`，或持有 `user.suspend` 的 `platform-user-admin`）将 bob 置为 `SUSPENDED`（FR-ADM-006）；非 `platform-admin` 的操作受目标规则约束（FR-TEN-021）。
  2. 系统撤销 bob 的所有会话与 PAT（≤ 60 s 生效，FR-IAM-008）；Gateway 的 JWKS/撤销列表更新。
  3. bob 在各 Team 中的运行工作空间按 Team 策略停止。
  4. 审计 `user.suspend`。
- **异常流**：
  - 1a. bob 是最后一个 `ACTIVE` 的 `platform-admin` → `409 LAST_PLATFORM_ADMIN`（INV-TEN-017）。
  - 1b. 操作者为 `platform-user-admin` 而 bob 持有其不具备的平台权限（如 `platform-admin`）→ `403 TARGET_PRIVILEGE_EXCEEDS_ACTOR`。
- **关联**：FR-IAM-008, FR-ADM-006, FR-TEN-021, INV-TEN-017, NFR-SEC-005

## UC-016 删除工作空间与回收

- **主角色**：R-DEV / 系统
- **主流程**：
  1. 用户删除 `STOPPED` 工作空间 → `DELETING`（若 `RUNNING` 先停止）→ `DELETED`（软删，FR-WS-004）。
  2. 保留期内列表中以"已删除"筛选可见；owner 可恢复（P1）。
  3. 保留期满，GC 调用 `DeleteVolume` 并删除非 `retain` 快照 → 硬删除记录（或标记 `purged`）。
- **异常流**：
  - 3a. `DeleteVolume` 失败 → GC 重试（指数退避），条件 `PurgeFailed` 可被运维看到。
- **关联**：FR-WS-004, FR-STO-001, FR-STO-005, NFR-OPS-007

## UC-017 插件开发者接入新的 RuntimeProvider（如公司内部 VM 平台）

- **主角色**：R-PLG
- **主流程**：
  1. 使用 SDK 脚手架生成 `RuntimeProvider` gRPC 服务骨架（FR-PLG-006）。
  2. 实现 `GetCapabilities`（声明 `isolationLevels: [vm]`、不支持 `ExecSnapshot` 则声明 `snapshot: false`；声明是否支持 Provider 作用域 `scopedManagement` 与本地选主 `localLeaderElection`，不支持时该 Cluster 只能有一个 Shard、不能开启备用，ADR-0018）与实例 CRUD；所创建的对象须带 cluster/shard/实体 ID 标记，List/Watch 只返回本 Shard 的对象（INV-RT-010）。
  3. 运行一致性测试套件通过。
  4. 以外部插件方式部署为 Agent 旁路进程，在 Cluster 注册时 `providerType: acme-vm`。
  5. 平台不改动任何核心代码即可调度到该 Provider。
- **关联**：FR-RT-001, FR-RT-014, FR-PLG-001, FR-PLG-003, FR-PLG-005, FR-PLG-006, G-004

## UC-018 平台滚动升级

- **主角色**：R-PA
- **主流程**：
  1. `helm upgrade` 控制面到 vN+1；新 Pod 启动时执行迁移（兼容 vN 读取）。
  2. 滚动期间 API 持续可用；Controller 新 leader 从数据库重建状态并继续未完成转换（NFR-AVL-004, NFR-OPS-006）。
  3. 随后逐个 Shard 升级 Agent（开启备用时先升级备用再触发切换，切换受 NFR-AVL-008 约束）；期间 vN Agent 与 vN+1 控制面兼容（NFR-OPS-005）；Cluster 有多个 Shard 时，缺少 `shardScopedOwnership`/`epochFencing` 能力的 Agent 被拒绝（ADR-0018 §13）。控制面滚动升级不触发 Agent 切换（NFR-AVL-008）。
- **异常流**：
  - 1a. 迁移失败 → 新 Pod 不就绪，旧 Pod 继续服务，`helm` 回滚。
- **关联**：FR-ADM-007, FR-RT-013, NFR-AVL-004, NFR-AVL-008, NFR-OPS-003, NFR-OPS-005, NFR-OPS-006

## UC-019 Team 归档

- **主角色**：R-TO
- **主流程**：
  1. owner 归档 Team → 所有工作空间停止、新建禁止、成员仍可只读查看（FR-TEN-011）。
  2. 30 天后 owner 删除 Team → 所有资源进入软删保留期 → GC。
- **关联**：FR-TEN-011, FR-WS-004

## UC-020 工作空间自动归档与恢复

- **主角色**：系统 / R-DEV
- **主流程**：
  1. 工作空间 `STOPPED` 超过 14 天且未 `pinned` → Controller 触发归档：创建 `kind: ARCHIVE` 快照（临时辅助实例读取卷）→ 上传成功后 `DeleteVolume` → `ARCHIVED`（FR-WS-006, FR-STO-003）。
  2. 用户启动 → `RESTORING`（选择任一可访问该 SnapshotStore 的 Cluster，新建卷并恢复）→ `PROVISIONING` → ... → `RUNNING`。
- **异常流**：
  - 1a. 上传失败 → 不删除卷，工作空间保持 `STOPPED`，`condition: ArchiveFailed`，下轮重试（NFR-AVL-006）。
- **关联**：FR-WS-006, FR-WS-014, FR-STO-003, FR-RT-004, NFR-AVL-006, NFR-PERF-006

## UC-021 Team Owner 创建子 Team 并委派管理

- **主角色**：R-TO（父 Team owner）、R-TA（子 Team admin）
- **前置条件**：Team `platform` 存在；深度未达上限。
- **主流程**：
  1. owner 在 `platform` 下创建子 Team `platform/backend`（`parentTeamId=platform`，slug `platform-backend` 全局唯一）；创建者成为该子 Team 的直接 `owner`（FR-TEN-013）。
  2. owner 将 bob 添加为 `platform-backend` 的直接 `admin`；bob 在父 Team 无直接成员身份。
  3. alice 为 `platform` 的 `member`；她在 `platform-backend` 中以继承成员身份出现（`inheritedFromTeamId=platform`，FR-TEN-014/017）。
  4. bob 在 `platform-backend` 中管理成员、项目与配额（在父 Team 配额上限内，FR-TEN-015）。
  5. `platform` 的 owner 仍可管理 `platform-backend`（继承 owner，不可被收窄）。
- **异常流**：
  - 1a. 深度超过 `maxTeamDepth` → `400 TEAM_DEPTH_EXCEEDED`。
  - 1b. 在个人 Team 下创建子 Team → `403 PERSONAL_TEAM_NO_CHILDREN`。
  - 3a. `platform-backend` 设置 `memberInheritance: none` → alice 不再是继承成员，但 `platform` 的 owner/admin 仍继承。
  - 2a. bob 试图在子 Team 中把 `platform` 的 owner 降为 member → `403 ROLE_ESCALATION_DENIED`（不能降低继承角色）。
- **后置条件**：树 `platform → platform-backend`；审计 `team.created{parentTeamId}`、`team.member.added`。
- **关联**：FR-TEN-013, FR-TEN-014, FR-TEN-017, FR-TEN-019, INV-TEN-009/010/013, ADR-0010

## UC-022 父 Team 配额约束子 Team

- **主角色**：R-TO / 系统
- **前置条件**：`platform` 配额 `maxRunningWorkspaces: 20`；子 Team `platform-backend`、`platform-frontend`。
- **主流程**：
  1. owner 为 `platform-backend` 设置 `maxRunningWorkspaces: 15`（≤ 父的 20，通过）。
  2. owner 为 `platform-frontend` 设置 `maxRunningWorkspaces: 25` → `400 QUOTA_EXCEEDS_PARENT_LIMIT{field, parentLimit: 20}`。
  3. 子树当前运行：backend 12、frontend 7、platform 直接 0 → 聚合 19。
  4. backend 用户再启动一个：backend 自身 13 ≤ 15 通过；祖先 `platform` 聚合 20 ≤ 20 通过 → 成功。
  5. frontend 用户再启动一个：frontend 8 ≤ 默认通过；祖先聚合 21 > 20 → `409 QUOTA_EXCEEDED{field: maxRunningWorkspaces, scope: ancestor, teamId: platform}`。
  6. 100 个并发启动请求分布在两个子 Team：成功数恰好使聚合不超过 20（祖先行锁串行化，NFR-ISO-002）。
- **关联**：FR-TEN-015, FR-TEN-006, INV-TEN-007, INV-TEN-011, NFR-ISO-002, FS-026

## UC-023 IdP 目录同步与离职用户停用

- **主角色**：系统 / R-PA
- **前置条件**：LDAP IdP 已启用 `directorySync`（FR-IAM-014）；组映射 `cn=backend` → `platform-backend` 的 `member`；bob 曾通过 LDAP 登录、仅有 LDAP Identity，且有 `RUNNING` 工作空间。
- **主流程**：
  1. 周期到达（或 platform-admin 点击"立即同步"）→ 持有 `global_lease` 的 controller 调用 LDAP 插件 `ListDirectory` 全量拉取用户与组。
  2. alice（已有 LDAP Identity）被加入 `cn=backend` → 获得 `platform-backend` 的 `member`（`source=IDP_MAPPING`）；其 Identity 属性按 LDAP 更新。
  3. bob 在 LDAP 中被禁用 → bob 的 LDAP Identity 置 `DISABLED`；bob 已无可用 Identity → `SUSPENDED`（reason `IdpDeprovisioned`）→ 会话/PAT ≤ 60 s 失效、Gateway 拒绝其访问、工作空间按策略停止（FR-IAM-008）。
  4. 同步结束写运行记录，审计 `idp.sync.completed`（含更新数、停用数、成员身份变更数、冲突数）。
- **异常流**：
  - 1a. LDAP 不可达或分页中途失败 → 本次同步失败，**不做任何停用**；告警；下周期重试（FS-029）。
  - 3a. 拟停用比例超过 `maxDeprovisionRatio` → 中止停用步骤并告警；platform-admin 确认后执行。
  - 2a. carol 在 `platform-backend` 已有 `MANUAL` 成员身份 → 不覆盖，记录冲突。
  - 2b. Team admin 试图移除 alice 的映射成员身份 → `409 MEMBERSHIP_MANAGED_BY_IDP`。
  - 3b. bob 另有本地账号 Identity → 仅 LDAP Identity 置 `DISABLED`，bob 保持 `ACTIVE`（默认处置，OQ-029）。
- **后置条件**：平台中的成员身份与停用状态反映 IdP 当前状态；平台未向 IdP 写入任何数据。
- **关联**：FR-IAM-008, FR-IAM-009, FR-IAM-014, FR-TEN-002, INV-TEN-014, ADR-0013, FS-029, OQ-029, OQ-030

## UC-024 HR 经 IdP 组获得平台用户管理员并挂起离职员工

- **主角色**：R-PUA（HR）/ R-PA / 系统
- **前置条件**：部署配置 `identity.groupMapping.allowPlatformRoles: true`；platform-admin 为 `corp-oidc` 配置平台角色映射 `hr-ops → platform-user-admin`（FR-IAM-009）；hannah（HR）属于 IdP 组 `hr-ops`；dave 为某 Team 的 `member`；erin 为 `platform-admin`。
- **主流程**：
  1. hannah 经 OIDC 登录 → 登录时同步为其创建 `platform-user-admin` 平台角色绑定（`source=IDP_MAPPING`），审计 `role.binding.granted`。
  2. hannah 在管理员区列出用户，查看 dave 的身份与所属 Team（`user.read`、`team.read.all`）。
  3. hannah 修改 dave 的显示名（`user.update`），并以必填 reason 挂起 dave（`user.suspend`）→ 撤销与停止链路同 UC-015。
  4. 审计事件 actor = hannah，`details.via = {kind: platform, role: platform-user-admin, source: IDP_MAPPING}`。
- **异常流**：
  - 1a. 部署未开启 flag → platform-admin 写入平台映射返回 `409 IAM_PLATFORM_ROLE_MAPPING_DISABLED`；可改由 platform-admin 手动授予（`role.assign`）。
  - 1b. platform-admin 试图把 `hr-ops` 映射到 `platform-admin` → `400 IAM_GROUP_MAPPING_ROLE_NOT_ALLOWED`。
  - 1c. hannah 被移出 `hr-ops` → 下次登录或目录同步时其平台绑定被删除，授权缓存与访问令牌按 ADR-0017 决策 9 失效。
  - 3a. hannah 试图挂起 erin → `403 TARGET_PRIVILEGE_EXCEEDS_ACTOR`。
  - 3b. hannah 试图重置 dave 的本地密码或修改其 `primaryEmail` → `403`（不可委派，OQ-038）。
  - 3c. hannah 试图授予任何平台角色（含给自己）→ `403`（无 `role.assign`）。
  - 3d. hannah 试图在任一 Team 中查看或启停工作空间 → `403`（`platform-user-admin` 不含 TEAM 类权限）。
- **后置条件**：dave 为 `SUSPENDED`；hannah 在任何 Team 中都没有权限；平台未向 IdP 写入任何数据。
- **关联**：FR-ADM-006, FR-IAM-008, FR-IAM-009, FR-TEN-020, FR-TEN-021, FR-TEN-022, INV-TEN-014, INV-TEN-016, ADR-0017, FS-032, OQ-038, OQ-039

## UC-025 运维以附加角色或平台角色管理工作空间（不进入内容）

- **主角色**：R-TO / R-TWO / R-PWO
- **前置条件**：根 Team `platform` 下有子 Team `platform-backend`；oscar 是 `platform` 的直接成员（基础角色 `auditor`）；victor 没有任何 Membership，持有平台角色 `platform-workspace-operator`。
- **主流程**：
  1. `platform` 的 owner 为 oscar 授予附加角色 `workspace-operator`（`member.role.update`，授予上界校验通过）；oscar 在 `platform` 的有效权限 = `auditor` ∪ `workspace-operator`。
  2. oscar 停止 `platform-backend` 中他人拥有的一个 `RUNNING` 工作空间（附加角色沿树继承）→ 成功；审计 `details.via = {kind: binding, role: workspace-operator, teamId: platform, inherited: true}`。
  3. oscar 试图打开该工作空间的 IDE 或删除它 → `403`（不含 `workspace.access*`、`workspace.delete`）。
  4. victor 在任意 Team 启动一个已停止的工作空间 → 成功（平台角色中的 TEAM 类权限对所有 Team 生效）；查看 Cluster 列表成功；修改 Cluster → `403`。
- **异常流**：
  - 1a. `platform` 的 admin 试图授予 oscar 一个含 admin 不具备权限的自定义角色 → `403 GRANT_EXCEEDS_GRANTOR`。
  - 1b. 为不是 `platform` 直接成员的用户授予附加角色 → `409 MEMBERSHIP_REQUIRED`。
  - 2a. `platform-backend` 设置 `memberInheritance: none` → oscar 的继承附加角色被阻断，步骤 2 返回 `403`。
  - 2b. oscar 被移出 `platform` → 其在 `platform` 的附加角色绑定一并删除（INV-TEN-015），授权缓存与访问令牌失效。
- **后置条件**：工作空间被停止；oscar 与 victor 未获得任何工作空间内容访问。
- **关联**：FR-TEN-005, FR-TEN-014, FR-TEN-020, FR-TEN-021, FR-TEN-022, INV-TEN-013, INV-TEN-015, INV-TEN-016, ADR-0017

## UC-026 Shard 排空、退役与丢失处置（P2，MS-03）

- **主角色**：R-PA / 系统 / R-DEV
- **前置条件**：Cluster 有 ≥ 2 个非 `DECOMMISSIONED` Shard（最后一个 Shard 只能随 Cluster 退役）。
- **主流程（计划内退役）**：
  1. 管理员 `cordon` Shard B → Scheduler 不再向 B 绑定新工作空间。
  2. 管理员 `drain` Shard B → B 进入 `DRAINING`：其上运行中的工作空间收到通知（默认 10 min 倒计时）后停止（`AutoStopped/ShardDrain`）；已停止的工作空间被排空归档（FR-WS-023）；`pinned` 工作空间的 owner 收到通知，在 `shardDrainNoticePeriod`（默认 72 h [Assumption]）后同样归档。
  3. B 上无绑定工作空间后回到 `CORDONED`；控制台显示作用域内孤儿的登记状态。
  4. 管理员 `decommission` B（守卫：无绑定工作空间、作用域内孤儿已登记或清理、非最后一个 Shard）→ 吊销 B 的 Gateway 与 Agent 凭据，停止路由下发；之后可删除 B 的 namespace 与 Helm release。
  5. 开发者之后启动被归档的工作空间 → 从归档恢复到其他 Shard（T15），工作空间 URL 随新 Shard 改变。
- **异常流（计划外丢失）**：
  - 2a. 某工作空间归档失败 → 保留在 B 上并告警，管理员可重试或对其执行强制退役。
  - 6a. Shard B 永久丢失（namespace 被回收、权限被吊销且无法恢复）→ 管理员确认数据丢失后 `force-decommission` B：B 上有归档快照的工作空间转为 `ARCHIVED`，其余转为 `FAILED(ShardLost)`；owner 收到通知；同 Cluster 其他 Shard 的工作空间不受影响（SMR-09）。
- **后置条件**：B 为 `DECOMMISSIONED`；无工作空间绑定 B。
- **关联**：FR-RT-015, FR-WS-023, FR-NET-011, INV-RT-010, SM-Shard, ADR-0018

---

## 用例 ↔ 角色覆盖矩阵

| 用例 | R-PA | R-PAU | R-TO | R-TA | R-TM/DEV | R-TAU | 系统 | R-PLG | R-PUA / R-PWO / R-TWO |
|---|---|---|---|---|---|---|---|---|---|
| UC-001 | ✓ | | | | | | | | |
| UC-002 | | | | | ✓ | | ✓ | | |
| UC-003 | ✓ | | | | | | ✓ | | |
| UC-004 | | | ✓ | ✓ | | | | | |
| UC-005 | | | | | ✓ | | ✓ | | |
| UC-006 | | | | | ✓ | | ✓ | | |
| UC-007 | | | | ✓ | ✓ | | ✓ | | |
| UC-008 | | | | | ✓ | | | | |
| UC-009 | | | | | ✓ | | | | |
| UC-010 | | | | | ✓ | | | | |
| UC-011 | | | ✓ | ✓ | ✓ | | | | |
| UC-012 | | ✓ | | | | ✓ | | | |
| UC-013 | ✓ | | | | ✓ | | | | |
| UC-014 | ✓ | | | | ✓ | ✓ | | | |
| UC-015 | ✓ | | | | | | ✓ | | ✓（R-PUA） |
| UC-016 | | | | | ✓ | | ✓ | | |
| UC-017 | | | | | | | | ✓ | |
| UC-018 | ✓ | | | | | | ✓ | | |
| UC-019 | | | ✓ | | | | ✓ | | |
| UC-020 | | | | | ✓ | | ✓ | | |
| UC-021 | | | ✓ | ✓ | ✓ | | | | |
| UC-022 | | | ✓ | | ✓ | | ✓ | | |
| UC-023 | ✓ | | | ✓ | ✓ | | ✓ | | |
| UC-024 | ✓ | | | | | | ✓ | | ✓（R-PUA） |
| UC-025 | | | ✓ | | | | | | ✓（R-TWO、R-PWO） |
| UC-026 | ✓ | | | | ✓ | | ✓ | | |
