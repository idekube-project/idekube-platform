# 用例

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 用例 |
| 状态 | Review |
| 版本 | 0.7.2 |
| 最后更新 | 2026-10-31 |
| 上游依赖 | [system-prd.md](system-prd.md)（角色定义）, [functional-requirements.md](functional-requirements.md), [non-functional-requirements.md](non-functional-requirements.md) |

> 0.7.2 变更（所有者 2026-10-31 批准的 MS-00 审查修复）：UC-018 的迁移审计按实际移动的版本记录、中途失败记 FAILURE，异常流 2a 写明 N-1 兼容的前提（NFR-OPS-003）。
> 0.7.1 变更（MS-00 收尾）：RPC 业务错误写作 `CODE/REASON`（ADR-0008 补充 0.7.1，所有者 2026-10-31 批准）；登录端点的错误仍为 HTTP 状态码。
> 0.7.0 变更（所有者 2026-10-18 裁决"按 realm 隔离"，ADR-0037）：UC-002 删除按邮箱自动关联的异常流 3a、增加用户名生成与 realm 内冲突（3d/3e）；UC-001 删除 `linkByEmail` 配置；UC-013 改写为"接入 LDAP 作为独立 realm 并迁移已有用户"；UC-024 写明经 IdP 映射获得的 `platform-user-admin` 不能迁移。
> 0.6.6 变更（所有者 2026-10-18 追加裁决；基线转为 Stable）：UC-002 步骤 2 按三级判定（ADR-0017 补充 0.6.6）。
> 0.6.5 变更（处置 2026-10-18 三份 v0.6.4 复审，`reviews/review-dispositions-v0.6.4.md`）：UC-002 步骤 2 改为按 IdP 当前的 `emailVerifiedPolicy` 判定（PR-080）。
> 0.6.3 变更（所有者 2026-10-17 裁决与 0.6.2 复审）：UC-003 删除 Gateway 服务凭据、Gateway 经 Agent 中继（ADR-0035）；UC-007 提醒渠道改为控制台与邮件、增加后台任务备选流（PR-077）；UC-026 多 Shard 改为 MS-02（PR-074）；UC-031 只写 slug 为 LATEST、跨主版本的提示、派生镜像（PR-073、PR-079）；UC-032 对账前拒绝新建/启动/恢复（ADR-0036）；角色矩阵 UC-032 补 R-DEV、删除重复行。
> 0.6.1 变更（所有者裁决 10、11）：UC-032 世代变更不再强制重新登录，管理员决定是否执行 `revoke-sessions`，删除依赖 `admin db expect-switchover` 的备选流 A2a（ADR-0033）；集群注册用例删除 `gatewayMode`，Agent 失联用例删除 tunnel 模式的分支（ADR-0031）。
> 0.6.0 变更（2026-10-20 三份评审与所有者 2026-10-21 裁决）：UC-005 写明创建时可任选模板、未选择时不提交、首次启动后换模板与 home、启动因模板被拒的自助出口、Gateway 经 Supervisor 入口转发（裁决 7、8，PR-059/060）；UC-010 增加 host key、CLI 前置条件与未安装 CLI 的备选流（裁决 5，PR-069）；UC-031 改为语义化版本与 GitHub Actions 式引用、撤回需先有修复版本、发布影响确认（裁决 8）；UC-032 按数据库世代与自动处置重写，覆盖故障切换与回退到旧状态两类场景、开发者视角与个别 Shard 的凭据处置（裁决 4，ADR-0030，PR-061/062/072）。
> 0.5.0 变更（所有者 issue #1~#6，2026-10-16）：UC-005 改为选择模板与 WorkspaceClass 的组合、Supervisor sidecar 与镜像自身的启动流程、Gateway 直达主容器（ADR-0023~0026）；UC-010 改为 SSH over WebSocket（`idekube ws ssh-config`，ADR-0026）；新增 UC-031（平台管理员发布模板版本与弃用模板，ADR-0025）、UC-032（数据库从备份恢复后的恢复流程，ADR-0022/0027）。
> 0.4.0 变更（用户 2026-10-19 裁决与 Round 5 复审）：UC-026 改写为管理员迁出路径（按 Shard 列出剩余工作空间、不可由 owner 取消的归档、停止后归档、`FAILED` 归档、提前清除已删除者），写明断开 Agent 再强制退役不是退役手段，并覆盖 MS-02 的 Cluster 退役（用户裁决 2、11、12，REL-070、PR-053、PR-054、PR-056）；UC-020 只有 owner 本人的固定取消归档、管理员归档不可取消（用户裁决 1、2）；UC-025 运维角色不能修改工作空间设置（用户裁决 1，PR-052）；UC-030 设置修改的权限、来源可见性与影响确认（PR-055）。
> 0.3.9 变更（用户 2026-10-18 裁决与 Round 4 复审）：UC-002/013 按邮箱的已验证状态与映射之后的平台角色判定自动关联（FR-IAM-015，REL-060、ARCH-067）；UC-020 重写为停止超时或立即归档、显式取消、`stop` 纯幂等、重试耗尽后的重新归档（PR-045/046/050）；UC-026 重写为"排空只表示不再放置 → 用户或管理员显式归档 → 退役"，删除排空通知与排空归档；UC-028 写明弃用对引用方的影响与删除条件（PR-044）；UC-030 写明来源不可变、Project 修改在下次启动生效、停止时修改工作空间设置（FR-WS-024，PR-047）。
> 0.3.8 变更（PR-036：按 UC 正文核对 P0 FR）：在 UC-001~005、UC-010~014、UC-017、UC-024~027 的相应步骤中写出所引用 FR 的行为（只出现在"关联"行的引用不再算数）；撤销 FR-NET-012、FR-OBS-002、FR-STO-008、FR-PLG-002 的错误映射（运维/技术需求，无用例，由 AC 直接覆盖，traceability §2/§6）；FR-NET-007 由 UC-001 移至 UC-003，FR-NET-010 由 UC-014 移至 UC-005；新增 UC-028（定义 WorkspaceClass）、UC-029（配置环境变量，含受限变量名被拒）、UC-030（建立 Project 并从 Project 创建工作空间）；UC-020 写明待定归档的可见性、固定与取消、无快照能力与重试上限（PR-039、REL-053）；UC-026 的排空改由 Shard 租约持有者的计时器推进（ARCH-053）；UC-027 后置条件列出不受影响的凭据（PR-043）；UC-002/013 的自动关联通知经邮件（PR-038）；UC-003 增加入口与控制台主机重叠被拒（REL-049）；角色覆盖矩阵增加 UC-028~030。
> 0.3.7 变更：UC-006（API 只写期望状态；优雅期满后经 Provider 删除并确认消失，REL-046）、UC-014 4b 与 UC-026（通知经邮件渠道，FR-OBS-010；MS-01 的恢复来源只有空卷，PR-029；强制退役只写期望状态，ARCH-045）、UC-018（`admin preflight` 只是可选检查、自动迁移的审计、`maxUnavailable=0`，PR-033/PR-034/REL-045）、UC-023 步骤 3（撤销只对新请求与新连接，REL-046）；新增 UC-027（应急轮换签名密钥并吊销全部会话，PR-033）；角色覆盖矩阵增加 UC-027 行。
> 0.3.6 变更：UC-002（linkByEmail 守卫、组声明缺失、IdP 重新启用后自动解封）、UC-004 3a（错误原因）、UC-005（前置条件）、UC-009（team 端口所需权限）、UC-010（SSH 用户名）、UC-014 4a（Cluster 强制退役，FR-RT-016）、UC-015（已建立连接的撤销范围）、UC-023（自动解封）、UC-024（注销唯一 owner）、UC-025（回调接口）、UC-026（强制退役守卫与恢复来源）；角色覆盖矩阵拆分 R-PUA、R-PWO、R-TWO 三列（PR-025）。
> 用例格式：ID、名称、主角色、前置条件、主流程、备选/异常流、后置条件、关联 FR/NFR。角色 ID 见 system-prd.md §2。横切需求 FR-TEN-010（租户归属）、FR-WS-019（领域事件与审计）、FR-OBS-003（结构化日志与脱敏）、FR-ADM-004（控制台）适用于全部用例，不在每个用例中重复列出（0.3.7，PR-033）。
> 0.3.4 变更：Shard 成为 Cluster 的统一分区单元（ADR-0018）——改写 UC-003（注册时指定 `default` Shard 的作用域、Agent 按 Shard 部署与主备、新增 Shard 的完整流程）、UC-014（失联与处置按 Shard）、UC-017（Provider 作用域与本地选主能力）、UC-018（按 Shard 升级 Agent）；新增 UC-026（Shard 排空、退役与丢失处置）。
> 0.3.3 变更：UC-015 主角色扩展为可委派的 R-PUA；新增 UC-024（HR 经 IdP 组获得平台用户管理员）、UC-025（运维以附加角色/平台角色管理工作空间）（ADR-0017）。

---

## UC-001 平台初始化部署并配置首个 IdP

- **主角色**：R-PA
- **前置条件**：已有 K8s 集群（或 Docker 主机）、PostgreSQL、S3 兼容存储、域名 `idekube.example.com` 与通配 `*.ws.idekube.example.com`。
- **主流程**：
  1. 管理员编写 `values.yaml`（数据库 DSN、域名、bootstrap admin 的本地账号、对象存储）并 `helm install idekube-platform`。
  2. 控制面启动，校验配置（FR-ADM-001），执行迁移（FR-ADM-007），创建 bootstrap admin 并授予其 `platform-admin` 平台角色（FR-TEN-004）。
  3. 管理员用本地账号（FR-IAM-006）登录控制台，进入"身份源"，添加 OIDC IdP（issuer、clientId、clientSecret、`usernameClaim`（默认 `preferred_username`）、`allowedEmailDomains`；IdP 的 `id` 即 realm slug，创建后不可改，0.7.0）。
  4. 系统校验 OIDC discovery 可达，保存并启用（FR-IAM-001）。
  5. 登录页出现"使用 公司 SSO 登录"按钮。
- **异常流**：
  - 3a. OIDC discovery 不可达 → 保存为 `enabled: false` 并提示错误；不影响已有登录方式。
  - 2a. 数据库不可达 → 进程退出码非 0，日志指明 DSN 问题；`/readyz` 失败（FR-OBS-007）。
- **后置条件**：平台可用，至少一个外部 IdP 启用。
- **关联**：FR-ADM-001, FR-ADM-007, FR-IAM-001, FR-IAM-006, FR-TEN-004, FR-OBS-007, NFR-OPS-001, NFR-OPS-002（0.3.8：FR-ADM-002 移至 UC-028，FR-NET-007 移至 UC-003，PR-036）

## UC-002 用户首次通过 OIDC 登录（JIT 供应）

- **主角色**：R-DEV
- **前置条件**：UC-001 完成；用户在企业 IdP 中存在。
- **主流程**：
  1. 用户访问控制台，点击 SSO 登录；系统生成 `state`/`nonce`/PKCE 并重定向到 IdP。
  2. IdP 认证后回调；系统校验 ID token，提取 `sub`、`email`、`name`、`groups`；邮箱是否已验证按 FR-IAM-015 的三级判定：管理员对该用户的信任设置 > 全局 `emailVerifiedPolicy`（默认 `FOLLOW_IDP_CLAIM`）> ID token 的 `email_verified`（显式 false 为未验证，缺失为已验证）（0.6.6，ADR-0017 补充 0.6.6，PR-080）；用户之后不能自行修改邮箱。
  3. 本 realm（`corp-oidc`）中无匹配 Identity；`email` 域在白名单内且 `allowSignup: true` → JIT 创建 User（`ACTIVE`，`realm = corp-oidc`，用户名由 `preferred_username` 规范化得到，如 `Alice.Smith@corp.com` → `alice-smith`，限定用户名 `alice-smith@corp-oidc`）、Identity（FR-IAM-007）、个人 Team（FR-TEN-007）；其他 realm 中邮箱相同的 User 不被考虑（FR-IAM-003，0.7.0）。
  4. 若配置了组映射（FR-IAM-009），按本次 IdP 返回的 groups 单向同步该 IdP 的 `IDP_MAPPING` 成员身份（`MANUAL` 成员身份不受影响）；同时以 IdP 返回值更新该 Identity 的属性。
  5. 签发会话 Cookie（FR-IAM-004），重定向到控制台首页；记录审计 `auth.login.success`（FR-IAM-013）。
- **异常流**：
  - 3a. （0.7.0 删除：按邮箱自动关联到已有 User，ADR-0037）同一个人此前以 local 账号或其他 IdP 使用平台 → 本次仍新建 `corp-oidc` realm 的 User；需要保留原账号的资源时由管理员跨 realm 迁移（UC-013、FR-IAM-016）。
  - 3d. （0.7.0）规范化后的用户名已被本 realm 其他用户占用 → 依次加后缀（`alice-smith-2`…），用尽或 `preferred_username` 缺失/规范化为空 → `403 IAM_USERNAME_UNRESOLVABLE`，不创建 User（FR-IAM-007）。
  - 3e. （0.7.0）本次的 `email` 已被本 realm 的另一个 User 使用 → `409 IAM_PRIMARY_EMAIL_TAKEN`，不创建 User，审计 `auth.login.denied`。
  - 3b. 域不在白名单 → 返回 `IAM_SIGNUP_NOT_ALLOWED`，审计 `auth.login.denied`。
  - 2a. `state` 不匹配/过期 → 400，审计 `auth.login.failed`。
  - 3c. 用户为 `SUSPENDED` 且 `suspensionSource = MANUAL` → 403 `IAM_USER_SUSPENDED`，审计 `auth.login.denied`；`suspensionSource = IDP_DEPROVISIONED` 且本次经该 IdP 认证成功 → 视为 IdP 已重新启用，自动解封后继续（0.3.6，OQ-029）。
  - 4a. IdP 未返回组声明（如组过多时的超额指示）→ 只新增映射、不移除任何映射成员身份（INV-TEN-018）。
- **后置条件**：用户拥有会话与个人 Team。
- **关联**：FR-IAM-001, FR-IAM-003, FR-IAM-004, FR-IAM-007, FR-IAM-009, FR-IAM-013, FR-TEN-007, FR-OBS-010, ADR-0037

## UC-003 平台管理员注册 Runtime Cluster

- **主角色**：R-PA
- **前置条件**：目标 K8s 集群中已为 `default` Shard 准备好一个 namespace（由管理员随 Helm release 创建，或由集群所有者预建），平台对该 namespace 拥有安装文档列出的权限（NFR-SEC-011）；集群可出站访问控制面地址。
- **主流程**：
  1. 管理员在控制台"集群"中点击"添加"（FR-RT-003），填写 `name`、`providerType: kubernetes`、`region`、`labels`、`snapshotStoreId`、Cluster 级 Provider 配置（StorageClass 等），以及 `default` Shard 的 Provider 作用域（namespace，默认 `idekube-ws-default` [Assumption]）与工作空间域（FR-NET-011, FR-RT-014）；该 Shard 的 Gateway 随 Agent 的 Helm chart 部署在同一集群中，用户到 Gateway 443 入口的路径由部署方按安装文档提供（0.6.1 删除 `gatewayMode`，FR-NET-008，ADR-0031）。
  2. 系统创建 Cluster（`PENDING`）与其 `default` Shard，生成该 Shard 的一次性注册令牌（24 h 有效）与 Helm 安装命令（含逐 Shard 前置清单：namespace、DNS、证书 SAN、权限清单；0.6.3 起不再有 Gateway 服务凭据，ADR-0035）。
  3. 管理员在目标集群该 namespace 中 `helm install idekube-agent --set token=...`（默认部署活跃 + 备用两个 Agent，可关闭备用，FR-RT-013）。
  4. Agent 启动并在 namespace 内本地选主；leader 用注册令牌调用 `Register`，获得按 Shard 签发的长期 Agent 服务凭据（FR-IAM-012；写入 namespace 内 Secret，备用只读）；上报 capabilities、作用域与 Provider 类型、容量（标明数据来源）。
  5. 控制面将 Cluster 置为 `ACTIVE`，`default` Shard 的 Agent 为 `CONNECTED`，Shard 显示备用是否在位；容量可见。
  6. 管理员按 Shard 的工作空间域配置通配 DNS 与证书，选择 TLS 终止方式（Gateway 以静态证书终止，或由上游负载均衡终止，FR-NET-007），部署该 Shard 的 Gateway（A-011，部署在该 Shard 的 namespace）；Gateway 以本 Shard CA 签发的证书连接本 Shard Agent 的中继（0.6.3，ADR-0035），启动时校验证书覆盖与入口不与控制台主机重叠后开始接收该 Shard 的路由。
- **异常流**：
  - 1a. 填写的作用域已被同一 Cluster 的其他 Shard 使用 → `SCOPE_TAKEN`。
  - 1b. 工作空间域、`pathHost` 与控制台主机重叠（例如 `pathHost` 等于控制台主机，或控制台主机位于 `*.<workspaceDomain>` 之下）→ `INVALID_ARGUMENT/SHARD_HOST_CONFLICTS_CONSOLE`，不创建（NFR-SEC-009、ADR-0021，0.3.8）。
  - 4a. 令牌过期 → Agent 退出并打印错误；管理员可按 Shard 重新生成令牌（FR-RT-013）。
  - 4b. Agent 版本不兼容 → 注册被拒，Shard 显示 condition `IncompatibleAgent`，Cluster 健康为 `DEGRADED`。
  - 4c. 权限不足（安装自检或首次调用失败）→ Agent 上报 `ProviderUnavailable`（reason 指明缺失的权限与修复提示），Shard 保持 `PENDING` 连通性。
  - 4d. Agent 本地配置的作用域或 Provider 类型与控制面不一致 → Shard condition `ConfigDrift`，Agent 拒绝服务（Cluster 级 Provider 配置由控制面按版本下发，不参与此比较，0.3.6）。
  - 4e. leader 兑换令牌后、写入凭据前崩溃 → 令牌已用、凭据丢失；管理员按 Shard 重新生成令牌（runbook）。
  - 5a. Agent 随后断连 → 该 Shard `UNREACHABLE`（见 UC-014）。
  - 6a.（P2，MS-03，OQ-045）管理员为该 Cluster 增加第二个 Shard：填写新的 namespace（作用域）与工作空间域 → 系统返回该 Shard 的 Agent 注册令牌与 Helm 命令（0.6.3 起无 Gateway 凭据） → 管理员在该集群的新 namespace 中部署 Agent 与 Gateway（0.6.1 删除 `gatewayMode`，ADR-0031）；新工作空间在 Agent `CONNECTED` 的 Shard 间分配，已有工作空间的 Shard 绑定不变。
- **后置条件**：Cluster 可被调度。
- **关联**：FR-RT-003, FR-RT-013, FR-RT-014, FR-NET-011, FR-NET-007, FR-NET-008, FR-IAM-012, NFR-SEC-009, NFR-SEC-011, ADR-0018, ADR-0021

## UC-004 Team Owner 创建团队并邀请成员

- **主角色**：R-TO
- **主流程**：
  1. 用户创建 Team（`slug: platform-team`），成为 owner（FR-TEN-001）。
  2. owner 设置 Team 配额在平台上限内（`maxRunningWorkspaces: 20`）与默认 class（FR-TEN-006/008）。
  3. owner 邀请 `alice@example.com` 为 `member`、`bob` 为 `admin`（FR-TEN-002）。
  4. alice 已存在 → 立即成为成员；bob 不存在 → 生成待处理邀请，bob 首次登录后自动接受（P1）。
  5. 上述创建、配额修改与成员变更各产生审计事件（`team.created`、`team.quota.updated`、`team.member.added`，FR-TEN-012）。
- **异常流**：
  - 1a. 平台策略禁止用户创建 Team（FR-ADM-003）→ `FAILED_PRECONDITION/TEAM_CREATION_DISABLED`。
  - 1b. `slug` 冲突 → `ALREADY_EXISTS/TEAM_SLUG_TAKEN`。
  - 3a. admin 试图将某人设为 owner → `PERMISSION_DENIED/GRANT_EXCEEDS_GRANTOR`（授予上界，FR-TEN-021）。
- **关联**：FR-TEN-001, FR-TEN-002, FR-TEN-003, FR-TEN-005, FR-TEN-006, FR-TEN-008, FR-TEN-012, FR-ADM-003

## UC-005 开发者从仓库 URL 创建并打开工作空间（核心用例）

- **主角色**：R-DEV（Team member）
- **前置条件**：用户已登录；已授权 GitHub SCM 连接（FR-SCM-002）；Team 有配额；至少一个 `ACTIVE` Cluster，且其中至少一个 `ACTIVE` Shard 的 Agent 为 `CONNECTED`（FR-RT-004）。
- **主流程**：
  1. 用户在控制台粘贴 `https://github.com/acme/app/tree/feature-x`，选择 Team `platform-team`，并可从该 Team 允许的列表中**任意**选择模板（如 `coder-conda@2`；控制台在 SCM 支持时预读并显示"仓库建议使用模板 X"，用户确认即为显式选择；不选则不提交该字段，继承 Project 或 Team 默认，FR-WS-011/025；模板的发布见 UC-031）与 WorkspaceClass（不选则取 Team 默认 class，FR-WS-007；class 的定义见 UC-028）；控制台即时显示二者组合的校验结果（如"所选 class 无 GPU，`featured-speit-ai` 的加速功能不可用"），点击"创建"。
  2. API 经 GitHub 的 `SCMProvider` 解析上下文（FR-SCM-001, FR-SCM-004）→ `{repo, ref: feature-x, refType: branch}`；校验 `workspace.create` 权限（FR-TEN-003）。
  3. 原子配额检查（FR-TEN-006, NFR-ISO-002）通过；创建 Workspace（`PENDING`，FR-WS-001），返回其 ULID `workspaceId`（此后 API、URL 与 SSH 一律以它寻址，名称可重名，FR-WS-022），控制台订阅状态流（FR-WS-010）。
  4. 启动命令写入时按模板引用解析版本（镜像 digest、服务入口、要求）、class 与 IDE 并做组合校验（FR-WS-025，阶段 1）；Controller 选择 Cluster（FR-RT-004）、创建 Volume（FR-STO-001）、调用 Provider `CreateInstance`（FR-RT-001）；状态 `PROVISIONING`。
  5. Kubernetes Provider（FR-RT-002）按控制面下发的隔离参数在所绑定 Shard 的 namespace 中创建 Pod：Supervisor 原生 sidecar（`restricted`）先启动，随后启动运行模板镜像的主容器（保留镜像入口，PSS `baseline`，按 Team 标签的网络策略，FR-RT-005/006），镜像拉取（私有镜像以平台/Team/用户级镜像仓库凭据拉取，FR-RT-007）；Supervisor 以投射 ServiceAccount token 向本 Shard 的 Agent 取得工作负载证书，Agent 经 mTLS 连接 Supervisor（FR-RT-006，ADR-0028）；状态 `INITIALIZING`。
  6. 主容器按镜像自身的流程初始化 home 与服务（code-server、sshd 等由镜像的 supervisord 托管，FR-WS-015）；Supervisor 在 home 初始化完成后把仓库克隆到 `/home/idekube/workspace`（git 凭据来自实例作用域的 Secret），读取 `.idekube.yaml` 上报（FR-WS-011，阶段 2），投递模板与仓库的任务由主容器中的任务执行器运行。
  7. 镜像 `/health` 中的主服务健康且内容已初始化 → `RUNNING`；控制台跳转该工作空间所绑定 Shard 的入口（子域名路由，如 `default` Shard 的 `https://<wsId>.ws.idekube.example.com/coder/`，FR-NET-001）；Gateway 校验会话（FR-NET-003）后把请求以 TLS 转发到该实例 Supervisor 的工作空间入口（mTLS：确认对端证书属于该实例，并以 Gateway 证书证明来源，0.6.3），Supervisor 经 Pod 内 loopback 转发到主容器的 nginx → code-server（ADR-0029）。
- **异常流**：
  - 3a. 配额超限 → `FAILED_PRECONDITION/QUOTA_EXCEEDED{field: maxRunningWorkspaces}`。
  - 3b. 所选 class 不在 Team 允许列表或已 `DEPRECATED` → `INVALID_ARGUMENT/WORKSPACE_CLASS_NOT_ALLOWED` / `WORKSPACE_CLASS_DEPRECATED`（FR-WS-007）。
  - 4a. 无可用集群 → `FAILED/reason=NoClusterAvailable`（FR-WS-018），用户可稍后重试。
  - 5a. 镜像拉取失败（含私有镜像缺少可用的镜像仓库凭据，FR-RT-007）→ `FAILED/reason=ImagePullFailed`，附带镜像名与 registry 错误；用户在控制台查看启动日志定位原因（FR-WS-020）。
  - 6a. 仓库无权限 → `FAILED/reason=RepositoryAccessDenied`，提示重新授权。
  - 1a. 所选模板与 class 的组合不满足能力校验（资源不足、架构不符、缺少必需的加速器）→ `FAILED_PRECONDITION/WORKSPACE_TEMPLATE_CLASS_INCOMPATIBLE{reason}`（FR-WS-025）。
  - 6b. `.idekube.yaml` 解析失败 → 以默认配置继续，`condition: ConfigWarning`；文件含 `image` → 忽略并 `ConfigWarning`；文件偏好的模板或 class 与本次不同 → `condition: ConfigChangePending`，下次启动生效（FR-WS-011）。
  - 6c. `init` 任务失败 → 仍进入 `RUNNING` 但 `condition: InitTaskFailed`（用户可在 IDE 中查看日志；用户确认 OQ-017）。
  - 5b. `PROVISIONING` 超过 10 min → `FAILED/reason=ProvisioningTimeout`，清理实例（NFR-AVL-007）。
  - 1b. 用户未选择模板，且首次启动时还读不到仓库偏好 → 首次启动使用继承的默认模板；内容初始化后读到 `.idekube.yaml` 偏好不同 → `ConfigChangePending`，控制台提示"仓库建议使用模板 X，下次启动生效"；用户也可在停止后自行改选（FR-WS-024 (2)，MS-01）。换用模板时 home 不会按新模板重新初始化（`HOME_NOT_REINITIALIZED` 警告），可勾选一次性的"按新模板重新初始化 home 配置"（P1，ADR-0023 补充 0.6.0 §4）。
  - 4b. 启动因模板被拒：精确固定的版本被撤回（`WORKSPACE_TEMPLATE_VERSION_WITHDRAWN`）、解析不到不低于下限的版本（`WORKSPACE_TEMPLATE_VERSION_UNAVAILABLE`），或新版本提高了资源要求而 class 不满足（`WORKSPACE_TEMPLATE_CLASS_INCOMPATIBLE`）→ 控制台按错误详情的 `remedies[]` 给出一键出口（改用修复版本、换用满足要求的 class、固定到当前已在使用的版本），owner 在停止状态下自行修改设置后重试（FR-WS-024 (2)，ADR-0025 补充 0.6.0 §4）。
  - 7b. 该工作空间的 Supervisor 崩溃 → IDE 与端口入口短暂不可用（503 `WORKSPACE_ENTRY_UNAVAILABLE`），kubelet 重启 sidecar 后客户端重连；进程与数据不受影响（ADR-0029 决策 6）。
  - 7a. IDE 打开后控制面短暂不可用 → 已持有工作空间访问 cookie 的 IDE 会话继续工作（Gateway 使用缓存的路由与 JWKS）；需要新 cookie 的访问看到"控制面暂不可用"页，控制面恢复后自动恢复（FR-NET-010）。
- **后置条件**：工作空间 `RUNNING`，审计 `workspace.create`、`workspace.start`、`workspace.access`。
- **关联**：FR-WS-001, FR-WS-007, FR-WS-010, FR-WS-011, FR-WS-015, FR-WS-024, FR-WS-025, FR-WS-018, FR-WS-020, FR-WS-022, FR-RT-001, FR-RT-002, FR-RT-004, FR-RT-005, FR-RT-006, FR-RT-007, FR-STO-001, FR-SCM-001, FR-SCM-002, FR-SCM-004, FR-NET-001, FR-NET-003, FR-NET-010, NFR-PERF-001, NFR-ISO-002, NFR-AVL-002（0.3.8：FR-WS-008 见 UC-029，FR-SCM-003 见 UC-030，FR-NET-012 为技术需求，PR-036）

## UC-006 开发者停止并重新启动工作空间

- **主角色**：R-DEV
- **主流程**：
  1. 用户点击"停止"；API 校验权限与状态（`RUNNING`），经命令入口写入 `desiredState=STOPPED`（generation + 1）；协调器随后把 `phase` 推进到 `STOPPING`（FR-WS-002, FR-WS-012；API 不直接写 `phase`）。
  2. Controller 调用 `StopInstance`；Supervisor 收到 SIGTERM，通知 IDE 保存、给任务 30 s 优雅退出。
  3. Provider 确认实例删除（卷保留）→ `STOPPED`。
  4. 次日用户点击"启动"：`STOPPED` → `PROVISIONING`（必须在所绑定 Shard，即卷所在的 Cluster 与 namespace，FR-RT-004）→ `INITIALIZING`（跳过克隆，执行 `command` 任务）→ `RUNNING`。
- **异常流**：
  - 1a. 状态为 `STOPPING` 时再次 `stop` → 幂等成功；`start` → `UNAVAILABLE/WORKSPACE_BUSY`。
  - 3a. 实例在优雅期内未退出 → 控制面请求 Provider 删除实例对象（带优雅期，不使用 `gracePeriodSeconds=0`）；对象确认消失后 `STOPPED` 并记录 `condition: ForcedStop`；`stopping` 超时仍未确认消失 → 保持 `STOPPING` 并加 `StopUnconfirmed`（state-machines §1.5）。
  - 4a. 所绑定 Shard 的 Agent `UNREACHABLE` → `start` 返回 `UNAVAILABLE/AGENT_UNAVAILABLE`，工作空间保持 `STOPPED`（0.3.4，ADR-0018）。
- **关联**：FR-WS-002, FR-WS-012, FR-RT-004, NFR-PERF-002, NFR-PERF-005, NFR-AVL-007

## UC-007 工作空间因无活动自动休眠

- **主角色**：系统（代表 R-TA 的策略）
- **主流程**：
  1. 该工作空间所绑定 Shard 的 Gateway 每 30 s 上报活动（请求、活跃的 IDE WebSocket、SSH over WebSocket 会话与 CLI 隧道，0.5.0，ADR-0026）。
  2. Controller 发现 `now - lastActivity > inactivityTimeout`（有效值；平台默认 2 h，可配置，OQ-012）→ 提前 5 min 在控制台（工作空间卡片与详情的倒计时）与邮件中提醒 owner（可靠渠道，FR-OBS-008）；IDE 内提醒为 best-effort（0.6.3 更正，PR-068/PR-077）。
  3. 到期仍无活动 → 自动执行停止流程（同 UC-006），`condition: AutoStopped/reason=Inactivity`（FR-WS-003）。
- **异常流**：
  - 2a. 用户在提醒期间点击控制台中的"保持运行"（邮件中的链接指向同一页面）→ 重置计时。
  - 2b. 无人连接、只有后台任务（构建、训练）在运行 → 默认不计为活动（只计实时活动，FR-WS-003），到期按主流程停止，控制台与停止通知写明原因"无人连接，后台任务不计为活动"；后台活动能力见 FR-WS-026（P2；0.6.4：由 Team owner 或 platform-admin 以配额项 `allowBackgroundActivity` 开启，OQ-084 decided）。
  - 1a. 主容器的主服务持续不健康但 Runtime 报告实例存在 → 标记 `Unreachable`，**不**按无活动停止，直到恢复或运维策略触发（FR-WS-017）；Supervisor sidecar 不可达只加信息级 `SupervisorUnavailable`（0.5.0）。
- **关联**：FR-WS-003, FR-WS-017, FR-WS-026, FR-OBS-008, FR-TEN-008, OQ-012, OQ-084

## UC-008 开发者创建快照并从快照创建新工作空间

- **主角色**：R-DEV
- **主流程**：
  1. 用户在 `RUNNING` 工作空间上点击"创建快照"，输入名称。
  2. Controller 调用 `ExecSnapshot`；Supervisor `sync` 后打包持久目录并上传 SnapshotStore（FR-STO-002）；Snapshot `CREATING` → `READY`。
  3. 用户在另一 Team 页面（同 Team）点击"从快照创建"，走 UC-005 流程，但 `INITIALIZING` 阶段改为 `RestoreVolume`。
- **异常流**：
  - 2a. 快照存储配额超限 → `FAILED_PRECONDITION/QUOTA_EXCEEDED{field: maxSnapshotStorageGiB}`。
  - 2b. 上传失败 → Snapshot `FAILED`，可重试；工作空间不受影响。
- **关联**：FR-WS-005, FR-WS-001, FR-STO-002, FR-STO-004, FR-STO-005, NFR-PERF-005

## UC-009 开发者暴露端口并分享给团队

- **主角色**：R-DEV
- **主流程**：
  1. 工作空间内应用监听 3000；Supervisor 自动发现并上报；IDE 内弹出"端口 3000 已打开"。
  2. 用户将可见性设为 `team`（需 `workspace.port.update`，默认仅本人的工作空间，FR-WS-009）。
  3. 同事（同 Team 的 owner/admin/member，持有 `workspace.port.access.team`）访问 `https://3000-<wsId>.ws.idekube.example.com`；控制台为其签发 `scope=team-ports` 的工作空间访问 token；Gateway 校验 token 的 `tid` 与该工作空间的 Team 一致（FR-NET-003、INV-IAM-007）后转发。
- **异常流**：
  - 2a. 控制台不提供 `public` 选项；API 请求携带非法可见性 → `INVALID_ARGUMENT`（平台不提供匿名公开端口，C-016）。
  - 3a. 非 Team 成员、Team auditor 或只持有职能角色 `workspace-operator` 者访问 → `403`，审计 `workspace.access.denied`。
  - 3c. 同事持 `team-ports` token 打开该工作空间的 IDE 或 `private` 端口 → `403`。
  - 2b. `workspace-operator` 试图把他人工作空间的端口改为 `team` → `403`（不持有 `workspace.port.update`）。
  - 3b. 未登录用户（或外部服务回调）访问 → 浏览器 302 到控制台登录，非浏览器 401；Gateway 不向实例转发（无匿名访问，FR-NET-004）。
- **关联**：FR-WS-009, FR-NET-001, FR-NET-003, FR-NET-004, C-016, FR-NET-013（工作空间之间的浏览器隔离，当前基线未提供，0.3.7）

## UC-010 开发者通过 SSH / CLI 接入工作空间

- **主角色**：R-DEV
- **前置条件**（0.6.0，PR-069）：已在本机（Linux、macOS 或 Windows）安装 CLI `idekube` 并以 PAT 登录（FR-ADM-005）。
- **主流程**：
  1. 用户在设置中添加 SSH 公钥（FR-IAM-011）。
  2. 用户执行 `idekube ws ssh-config >> ~/.ssh/config`（0.5.0，FR-NET-005）：为每个可访问的工作空间生成以工作空间 ID 为主机别名、`ProxyCommand idekube ws ssh-proxy %h` 的条目，并以 `HostKeyAlias` 与 `UserKnownHostsFile` 写入从控制面取得的该工作空间 host key 公钥（0.6.0，所有者裁决 5）；之后 `ssh <wsId>`、`scp`、VS Code Remote-SSH 与 JetBrains Gateway 都使用它。
  3. `ssh-proxy` 以 PAT（FR-IAM-005）换取工作空间访问 token，经 443 打开 `wss://<wsId>.<workspaceDomain>/_idk/ssh`；Gateway 认证、要求 `scope=full`、写访问审计后经 Supervisor 透明转发到工作空间主容器的 sshd（ADR-0029）；sshd 出示该工作空间固定的 host key，重启或换用模板后客户端都不会出现主机标识变化的警告；sshd 以 owner 已注册的公钥认证；会话计入活动（FR-WS-003）。
  4. 或使用 CLI `idekube ws ssh <wsId>` / `idekube port-forward <wsId> 5432:5432`（经 `/_idk/tunnel`，FR-ADM-005、FR-NET-006）。
- **异常流**：
  - 3a. 工作空间 `STOPPED` → `ssh-proxy` 收到 404 并提示"工作空间未运行"（P1：自动触发启动并等待）。
  - 3b. 只持有 `team-ports` 授权，或无权访问 → 403，审计 `workspace.ssh.denied`。
  - 3c. 用户的公钥未注册 → sshd 拒绝（`Permission denied (publickey)`）；平台管理员经 `workspace.access.any` 的 SSH 访问待 OQ-076。
  - 3d. 访问令牌被撤销 → 新连接被拒；已建立的会话由 Supervisor 中的会话守卫在 ≤ 60 s 内关闭；任何会话至迟在最长连接时长（24 h 加抖动）到期时关闭并要求重新认证（FR-NET-015）。
  - 2a. 用户想使用自己的 host key（如迁移已有环境）→ 在工作空间停止时经设置上传私钥（`ssh_host_key`，只写），下次启动生效；平台不做轮换（FR-WS-024 (2)）。
  - 2b. 本机未安装 CLI → 无法使用 SSH 入口（SSH over WebSocket 需要 `ssh-proxy`）；控制台给出各平台的 CLI 安装说明。能否以通用 WebSocket 代理工具代替为 Unknown（不在验收范围）。
- **关联**：FR-IAM-005, FR-IAM-011, FR-NET-005, FR-NET-006, FR-NET-014, FR-NET-015, FR-WS-003, FR-ADM-005

## UC-011 Team Admin 设置配额与配额超限行为

- **主角色**：R-TA / R-TO
- **主流程**：
  1. owner 将 `maxRunningPerUser` 设为 2。
  2. alice 已有 2 个 `RUNNING`，启动第 3 个 → `FAILED_PRECONDITION/QUOTA_EXCEEDED{field: maxRunningPerUser, limit: 2, current: 2}`。
  3. alice 停止一个后再启动 → 成功。
  4. 100 个并发创建请求在 `maxWorkspaces: 50` 下仅 50 个成功（NFR-ISO-002）。
- **异常流**：
  - 1a. 设置值超过平台策略中的配额上限（FR-ADM-003）→ `INVALID_ARGUMENT/QUOTA_EXCEEDS_PLATFORM_LIMIT`。
  - 1b. 降低配额低于当前用量 → 允许保存，但新建/启动被拒直到降到配额内（不强制停止）[Assumption]。
- **关联**：FR-TEN-006, FR-TEN-003, FR-ADM-003, NFR-ISO-002

## UC-012 审计员查询并导出审计日志

- **主角色**：R-PAU / R-TAU
- **主流程**：
  1. Team auditor 打开"审计"页面，按时间范围与 `action: workspace.*` 过滤（FR-OBS-006）。
  2. 系统仅返回该 Team 的事件（NFR-ISO-001）。
  3. 导出 JSONL；导出本身也产生审计事件 `audit.export`，经同事务 outbox 写入（FR-OBS-001）。
- **异常流**：
  - 1a. Team auditor 请求其他 Team → `403`。
- **关联**：FR-OBS-001, FR-OBS-006, FR-TEN-003, NFR-OBS-003

## UC-013 接入 LDAP 作为第二身份源（独立 realm）并迁移已有用户（0.7.0 按 ADR-0037 改写，原"关联已有用户"）

- **主角色**：R-PA / R-PUA（`MANUAL` 来源的 `platform-user-admin`）
- **前置条件**：已有 local realm 与 `corp-oidc` realm；alice 以 `alice@corp-oidc` 使用平台，拥有工作空间与 Team 成员身份。
- **主流程**：
  1. platform-admin 添加 `type: ldap` IdP，`id: corp-ldap`（realm slug，创建后不可改），配置 bind DN、user search base、属性映射（`mail` → email）与 `usernameClaim: uid`（FR-IAM-007）；LDAP 没有"邮箱已验证"的概念，按 FR-IAM-015 在默认策略下视为已验证。
  2. 公司决定把 alice 的身份源从 OIDC 换为 LDAP。alice 若已经用 LDAP 登录过，系统已在 `corp-ldap` realm 为她 JIT 创建了另一个 User `alice@corp-ldap`（与 `alice@corp-oidc` 无关联，FR-IAM-003）；管理员从该重复账号的 Identity 读取 LDAP `subject` 并注销它（释放其 Identity、用户名与邮箱）。
  3. 管理员调用 `MigrateUserRealm{user_id=alice@corp-oidc 的 ID, target_realm=corp-ldap, target_subject=<LDAP subject>, reason}`（FR-IAM-016）：alice 的 User 改属 `corp-ldap`、绑定 LDAP Identity，限定用户名变为 `alice@corp-ldap`；工作空间、个人 Team、`MANUAL` 成员身份与角色绑定不变；她的全部会话与 PAT 被撤销，`corp-oidc` 映射产生的成员身份被删除；审计 `user.realm.migrated`，alice 收到通知邮件。
  4. alice 经 LDAP 登录，`corp-ldap` 的组映射按其 LDAP 组生效；她重新创建所需的 PAT。
- **异常流**：
  - 1a. LDAP 插件为外部进程且不可达 → IdP 显示 `unhealthy`，登录页隐藏该入口，其他 IdP 不受影响（FR-PLG-005）。
  - 2a. 管理员未注销重复账号即迁移 → `ALREADY_EXISTS/IAM_REALM_MIGRATION_IDENTITY_TAKEN`（`details.userId` 指向重复账号），无任何写入。
  - 3a. `corp-ldap` 中已有另一个人使用 `alice` 或 alice 的邮箱 → `IAM_USERNAME_TAKEN` / `IAM_PRIMARY_EMAIL_TAKEN`；管理员以 `target_username` 指定另一个用户名，或先处置冲突账号。
  - 3b. 操作者为经 IdP 映射获得的 `platform-user-admin` → `403`（映射绑定不授予 `user.realm.migrate`，OQ-086）；操作者试图迁移自己 → `IAM_REALM_MIGRATION_SELF`。
  - 3c. 请求响应丢失后重试 → 返回 `already_migrated = true`，不重复撤销与通知。
  - 4a. LDAP 的 `uid` 无法规范化为合法用户名（新用户 JIT 时）→ `403 IAM_USERNAME_UNRESOLVABLE`，由管理员修正 `usernameClaim`。
- **后置条件**：alice 只有一个 User（`alice@corp-ldap`），其资源与 `MANUAL` 权限保持不变；平台未向任何 IdP 写入数据。
- **关联**：FR-IAM-001, FR-IAM-002, FR-IAM-003, FR-IAM-007, FR-IAM-016, FR-ADM-006, FR-OBS-010, FR-PLG-003, FR-PLG-005, INV-IAM-011, ADR-0037

## UC-014 Shard 的 Agent 失联时的系统行为与运维处置

- **主角色**：系统 / R-PA / R-DEV
- **主流程**：
  1. 某 Shard 的活跃 Agent 心跳中断 > 60 s → 该 Shard 的 Agent 连通性为 `UNREACHABLE`；该 Shard 上所有工作空间获得 `condition: AgentUnreachable`，`phase` 不变（NFR-AVL-003）；Cluster 健康显示 `DEGRADED`（全部 Shard 失联时为 `UNREACHABLE`），conditions 指明是哪个 Shard。
  2. 调度器不再选择该 Shard；用户对其上工作空间的 `start` 返回 `AGENT_UNAVAILABLE`；`stop`：MS-01 拒绝（`AGENT_UNAVAILABLE`），MS-02 接受并排队（`desiredState=STOPPED`，该 Shard 的 Agent 重连对账后执行）（用户确认 OQ-020，FR-WS-021）；同 Cluster 其他 Shard 的工作空间照常启停。
  3. Gateway 直连 Supervisor 入口，不经 Agent，因此 IDE 继续可用（0.6.1 删除 tunnel 模式，ADR-0031）；Supervisor 的工作负载证书在本 Shard 全部 Agent 不可达超过其剩余有效期后过期（FS-065）。
  4. 该 Shard 的 Agent 以指数退避自动重连（FR-RT-012；或备用接管，NFR-AVL-008）→ 本 Shard 全量对账（FR-RT-008），差异修正，条件清除。
- **异常流**：
  - 1a. 只是活跃 Agent 进程失效且开启了备用 → 备用在 NFR-AVL-008 时限内接管，用户不感知 `AgentUnreachable`（或只短暂出现）。
  - 4a. 该 Shard 永久丢失（例如 namespace 被回收）→ 运维对该 Shard 执行强制退役（UC-026），只影响该 Shard。
  - 4b. 整个 Cluster 永久丢失（集群被销毁；MS-01 起适用）→ 全部 Shard 的 Agent 连续失联超过 `runtime.forceDecommissionAfter`（默认 24 h [Assumption]）后，运维确认数据丢失并执行 Cluster 强制退役（FR-RT-016）：管理 RPC 只把 Cluster 与其 Shard 置 `DECOMMISSIONED`、吊销凭据并写入各工作空间的期望状态，协调器随后把工作空间推进为 `FAILED(ClusterLost)`（`PENDING` 重新调度、`RESTORING` 回到 `ARCHIVED`、已删除者保持 `DELETED`）；owner 经邮件收到通知（FR-OBS-010，发往其已验证邮箱），并在控制台的工作空间详情中看到原因与恢复选项；之后开发者 `start` 必须给出恢复来源，不自动采用归档——MS-01 没有快照能力，可选来源只有空卷，快照恢复从 MS-02 起可用；失联未超过阈值时强制退役被拒。
- **关联**：FR-RT-008, FR-RT-012, FR-RT-013, FR-RT-016, FR-WS-021, FR-OBS-010, NFR-AVL-003, NFR-AVL-008, ADR-0018, FS-022（0.3.8：撤销 FR-OBS-002（技术需求）、FR-NET-010（移至 UC-005）、FR-RT-003 与 NFR-AVL-002 的引用，PR-036）

## UC-015 平台管理员（或平台用户管理员）挂起用户

- **主角色**：R-PA / R-PUA
- **主流程**：
  1. 管理员（`platform-admin`，或持有 `user.suspend` 的 `platform-user-admin`）将 bob 置为 `SUSPENDED`（FR-ADM-006）；非 `platform-admin` 的操作受目标规则约束（FR-TEN-021）。
  2. 系统撤销 bob 的所有会话与 PAT（对新请求与新连接 ≤ 60 s 生效，FR-IAM-008）；Gateway 的撤销列表更新。bob 已建立的 IDE WebSocket、SSH 会话在当前基线中不会被主动断开（OQ-054），直到工作空间按策略停止。
  3. bob 在各 Team 中的运行工作空间按 Team 策略停止。
  4. 审计 `user.suspend`。
- **异常流**：
  - 1a. bob 是最后一个 `ACTIVE` 的 `platform-admin` → `FAILED_PRECONDITION/LAST_PLATFORM_ADMIN`（INV-TEN-017）。
  - 1b. 操作者为 `platform-user-admin` 而 bob 持有其不具备的平台权限（如 `platform-admin`）→ `PERMISSION_DENIED/TARGET_PRIVILEGE_EXCEEDS_ACTOR`。
  - 1c. 管理员挂起一个已因 IdP 停用而挂起的用户 → `suspensionSource` 改为 `MANUAL`，此后 IdP 重新启用也不会自动解封。
- **关联**：FR-IAM-008, FR-ADM-006, FR-TEN-021, INV-TEN-017, NFR-SEC-005

## UC-016 删除工作空间与回收

- **主角色**：R-DEV / 系统
- **主流程**：
  1. 用户删除 `STOPPED` 工作空间 → `DELETING`（若 `RUNNING` 先停止）→ `DELETED`（软删，FR-WS-004）。
  2. 保留期内列表中以"已删除"筛选可见；owner 可恢复（P1）。
  3. 保留期满，GC 调用 `DeleteVolume` 并删除非 `retain` 快照 → 硬删除记录（或标记 `purged`）。
- **异常流**：
  - 3a. `DeleteVolume` 失败 → GC 重试（指数退避），条件 `PurgeFailed` 可被运维看到。
- **关联**：FR-WS-004, FR-STO-001, FR-STO-005, NFR-OPS-007（0.3.8 撤销 FR-STO-008：孤儿卷 GC 是运维/技术需求，不是本用例的保留期满清除，PR-036）

## UC-017 插件开发者接入新的 RuntimeProvider（如公司内部 VM 平台）

- **主角色**：R-PLG
- **主流程**：
  1. 使用 SDK 脚手架为扩展点 `runtime.provider.v1`（扩展点注册表中的版本化接口，FR-PLG-001）生成 `RuntimeProvider` gRPC 服务骨架（FR-PLG-006）。
  2. 实现 `GetCapabilities`（不支持 `ExecSnapshot` 则声明 `snapshot: false`；声明 WorkspaceClass `providerExtensions` 可用的键白名单 `providerExtensionKeys`（0.3.7 删除隔离级别声明，Provider 不声明隔离能力）；声明是否支持 Provider 作用域 `scopedManagement` 与本地选主 `localLeaderElection`，不支持时该 Cluster 只能有一个 Shard、不能开启备用，ADR-0018）与实例 CRUD；所创建的对象须带 cluster/shard/实体 ID 标记，List/Watch 只返回本 Shard 的对象（INV-RT-010）。
  3. 运行一致性测试套件通过。
  4. 以外部插件方式部署为 Agent 旁路进程：在 Agent 配置的 `plugins:` 段声明该插件（`mode: external`、`endpoint`、`config`），Agent 启动时按插件提供的 JSON Schema 校验配置（FR-PLG-004）；在 Cluster 注册时 `providerType: acme-vm`。
  5. 平台不改动任何核心代码即可调度到该 Provider。
- **异常流**：
  - 4a. 插件配置缺少必填项或不符合 schema → Agent 启动失败并输出 `plugins[i].config.<path>`（FR-PLG-004）。
- **关联**：FR-RT-001, FR-RT-014, FR-PLG-001, FR-PLG-003, FR-PLG-005, FR-PLG-006, G-004（0.3.8 撤销 FR-PLG-002：内置插件的注册与包装是技术需求，本用例是外部插件，PR-036）

## UC-018 平台滚动升级

- **主角色**：R-PA（兼部署者，system-prd §2）
- **前置条件**：控制面以 Helm 部署，server/controller/gateway 的 Deployment 为 `maxUnavailable: 0`（NFR-SEC-002）。
- **主流程**：
  1. （可选）运维执行 `idekube-platform admin preflight`（只读：DB 连通、迁移版本、KeyProvider 健康），或由 Helm pre-upgrade hook 执行；它只是提前发现问题的检查，不是保证（FR-ADM-008、NFR-SEC-002）。
  2. `helm upgrade` 控制面到 vN+1；新 Pod 启动时执行迁移（兼容 vN 读取）；实际执行了迁移的进程写审计 `platform.migration.applied`（actor `SYSTEM`，含迁移前后的 schema 版本，FR-ADM-007；0.7.2：版本取实际移动到的值，先写 L0 再带重试写 L1，不因关停信号丢失）；若自动迁移被禁用，运维先执行 `idekube-platform migrate up`，该子命令在生效前写 L0 审计（actor `OPERATOR`，FR-ADM-008）。
  3. 新副本就绪后才终止旧副本；滚动期间 API 持续可用；Controller 新 leader 从数据库重建状态并继续未完成转换（NFR-AVL-004, NFR-OPS-006）。
  4. 随后逐个 Shard 升级 Agent（开启备用时先升级备用再触发切换，切换受 NFR-AVL-008 约束）；期间 vN Agent 与 vN+1 控制面兼容（NFR-OPS-005）；Cluster 有多个 Shard 时，缺少 `shardScopedOwnership`/`epochFencing` 能力的 Agent 被拒绝（ADR-0018 §13）。控制面滚动升级不触发 Agent 切换（NFR-AVL-008）。
- **异常流**：
  - 1a. preflight 报告 KeyProvider 不健康 → 运维推迟升级；即使跳过检查继续升级，新副本因无法加载密钥而不就绪，滚动停滞、旧副本继续服务（FS-047），KMS 恢复后滚动自动继续；确需在 KMS 恢复前替换副本时按 runbook 紧急覆盖。
  - 2a. 迁移失败 → 新 Pod 不就绪，旧 Pod 继续服务，`helm` 回滚；（0.7.2）若失败或被中断之前已经移动了 schema，`platform.migration.applied` 以 outcome FAILURE 记录实际到达的版本与错误；旧 Pod 能否在新 schema 上继续服务取决于迁移的 N-1 兼容（NFR-OPS-003：首个发布标签之后每个迁移都须满足）。
  - 2b. 本地审计目录不可写导致 `migrate up` 不执行 → 运维按配置优先级把 `observability.audit.localFile.dir` 指向可写路径后重试（FR-ADM-008；应急场景是否另设旁路见 OQ-061）。
- **后置条件**：控制面为 vN+1；审计员可在 `audit_events` 中按 `platform.migration.applied` 或 actor `OPERATOR` 追溯本次 schema 变更。
- **关联**：FR-ADM-007, FR-ADM-008, FR-RT-013, NFR-AVL-004, NFR-AVL-008, NFR-OPS-003, NFR-OPS-005, NFR-OPS-006, NFR-SEC-002, FS-047

## UC-019 Team 归档

- **主角色**：R-TO
- **主流程**：
  1. owner 归档 Team → 所有工作空间停止、新建禁止、成员仍可只读查看（FR-TEN-011）。
  2. 30 天后 owner 删除 Team → 所有资源进入软删保留期 → GC。
- **关联**：FR-TEN-011, FR-WS-004

## UC-020 工作空间归档（停止超时或立即归档）与恢复

- **主角色**：系统 / R-DEV；参与者：R-PA、R-TWO
- **前置条件**：所绑定 Cluster 的 Provider 声明 `snapshot` 能力且 Cluster 配置了 SnapshotStore（MS-02 起；MS-01 没有快照能力，见 1b）。
- **主流程**：
  1. 工作空间 `STOPPED` 超过 `archiveAfterStoppedDays`（默认 14 天）且未 `pinned` → 计时器经命令入口写入 `desiredState=ARCHIVED`（reason `StoppedTimeout`，不写 `phase`），工作空间带 condition `ArchivePending`（原因、预计开始时间），控制台与 CLI 显示"即将归档"（FR-WS-006 (a)(2)）。
  2. 协调器推进 `ARCHIVING`：创建 `kind: ARCHIVE` 快照（临时辅助实例读取卷）→ 快照 `READY` 后删除卷 → `ARCHIVED`，`ArchivePending` 清除，工作空间与 Shard 解绑（FR-STO-003）。
  3. 用户启动 → `RESTORING`（选择任一可访问该 SnapshotStore 且为 `ACTIVE` 的 Cluster 与 Shard，不选 `CORDONED`/`DRAINING`，新建卷并恢复）→ `PROVISIONING` → ... → `RUNNING`。
- **备选 / 异常流**：
  - 1a. owner 在归档开始前点击"取消归档，保持停止"（`CancelPendingArchive`，`workspace.archive.cancel`）→ 期望改回 `STOPPED`、`ArchivePending` 清除，停止超时计时从此刻重新开始，审计 `workspace.archive_cancelled`；owner 本人设置 `pinned=true` 同样取消原因为 `StoppedTimeout` 的待定归档，且此后不再因停止超时归档（FR-WS-006 (3)、FR-WS-014；0.4.0：Team 管理员或运维角色固定不取消已写入的归档意图）；`start` 照常启动（0.3.9，用户裁决）；归档原因为管理员操作时，取消与启动都返回 `FAILED_PRECONDITION/ADMIN_ARCHIVE_PENDING`（0.4.0，用户裁决 2，UC-026）。
  - 1b. 所绑定 Cluster 没有快照能力或未配置 SnapshotStore → 不写入归档意图，工作空间保持 `STOPPED`，带信息级 condition `ArchiveUnavailable`（控制台显示"所在集群未启用归档"，不作为故障），不产生任何快照记录；用户的立即归档返回 `FAILED_PRECONDITION/ARCHIVE_UNAVAILABLE`（0.3.8，REL-053；0.3.9，PR-050）。
  - 1c. owner 对已停止的工作空间点击"立即归档"（`ArchiveWorkspace`，`workspace.archive`）→ 写入归档意图（reason `UserRequested`，不受 `pinned` 限制），之后同步骤 2；对运行中的工作空间 → `FAILED_PRECONDITION/WORKSPACE_NOT_STOPPED`（FR-WS-006 (b)，0.3.9）。
  - 1d. 运维角色（`workspace-operator`）批量停止工作空间时遇到待定归档的已停止工作空间 → `stop` 返回 200，不改变任何状态，待定归档与计时不变；运维调用 `CancelPendingArchive` → `403`（不持有 `workspace.archive.cancel`，0.3.9，PR-045）；运维经 `UpdateWorkspace` 把它固定 → 固定生效，但待定归档不被取消（0.4.0，用户裁决 1）。
  - 2a. 上传失败 → 不删除卷，工作空间回到 `STOPPED`，condition `ArchiveFailed`（含已失败次数）与 `ArchivePending` 显示"归档失败，重试中"，按退避重试（NFR-AVL-006）；其间取消、固定或 `start` 都会停止重试。
  - 2b. 连续失败达到上限（测试注入）→ 系统经取消归档的命令把期望改回 `STOPPED`（0.4.0，REL-067）、`ArchiveFailed` 的 reason 为 `RetryExhausted`，告警给平台管理员；不通知用户，控制台说明"自动归档已暂停，数据保留在原卷，无需操作"；停止超时计时器不再为它写入归档意图。平台管理员修复对象存储后执行 `RetryArchive`（单个工作空间或按 Shard，`workspace.archive.retry`）→ 清除该 condition、`archiveAttempts` 清零并重新写入归档意图；用户 `start` 同样清除该 condition（FR-WS-006 (4)(5)，0.3.9，PR-046）。
  - 3a. 恢复失败或超时 → 回到 `ARCHIVED` 并带 `RestoreFailed`；平台不自动重试，用户再次 `start` 才重新恢复（FR-WS-018，0.3.8，ARCH-056）。
- **关联**：FR-WS-006, FR-WS-014, FR-WS-018, FR-STO-003, FR-RT-004, NFR-AVL-006, NFR-PERF-006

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
  - 1a. 深度超过 `maxTeamDepth` → `INVALID_ARGUMENT/TEAM_DEPTH_EXCEEDED`。
  - 1b. 在个人 Team 下创建子 Team → `FAILED_PRECONDITION/PERSONAL_TEAM_NO_CHILDREN`。
  - 3a. `platform-backend` 设置 `memberInheritance: none` → alice 不再是继承成员，但 `platform` 的 owner/admin 仍继承。
  - 2a. bob 试图在子 Team 中把 `platform` 的 owner 降为 member → `PERMISSION_DENIED/ROLE_ESCALATION_DENIED`（不能降低继承角色）。
- **后置条件**：树 `platform → platform-backend`；审计 `team.created{parentTeamId}`、`team.member.added`。
- **关联**：FR-TEN-013, FR-TEN-014, FR-TEN-017, FR-TEN-019, INV-TEN-009/010/013, ADR-0010

## UC-022 父 Team 配额约束子 Team

- **主角色**：R-TO / 系统
- **前置条件**：`platform` 配额 `maxRunningWorkspaces: 20`；子 Team `platform-backend`、`platform-frontend`。
- **主流程**：
  1. owner 为 `platform-backend` 设置 `maxRunningWorkspaces: 15`（≤ 父的 20，通过）。
  2. owner 为 `platform-frontend` 设置 `maxRunningWorkspaces: 25` → `INVALID_ARGUMENT/QUOTA_EXCEEDS_PARENT_LIMIT{field, parentLimit: 20}`。
  3. 子树当前运行：backend 12、frontend 7、platform 直接 0 → 聚合 19。
  4. backend 用户再启动一个：backend 自身 13 ≤ 15 通过；祖先 `platform` 聚合 20 ≤ 20 通过 → 成功。
  5. frontend 用户再启动一个：frontend 8 ≤ 默认通过；祖先聚合 21 > 20 → `FAILED_PRECONDITION/QUOTA_EXCEEDED{field: maxRunningWorkspaces, scope: ancestor, teamId: platform}`。
  6. 100 个并发启动请求分布在两个子 Team：成功数恰好使聚合不超过 20（祖先行锁串行化，NFR-ISO-002）。
- **关联**：FR-TEN-015, FR-TEN-006, INV-TEN-007, INV-TEN-011, NFR-ISO-002, FS-026

## UC-023 IdP 目录同步与离职用户停用

- **主角色**：系统 / R-PA
- **前置条件**：LDAP IdP 已启用 `directorySync`（FR-IAM-014）；组映射 `cn=backend` → `platform-backend` 的 `member`；bob 曾通过 LDAP 登录、仅有 LDAP Identity，且有 `RUNNING` 工作空间。
- **主流程**：
  1. 周期到达（或 platform-admin 点击"立即同步"）→ 持有 `global_lease` 的 controller 调用 LDAP 插件 `ListDirectory` 全量拉取用户与组。
  2. alice（已有 LDAP Identity）被加入 `cn=backend` → 获得 `platform-backend` 的 `member`（`source=IDP_MAPPING`）；其 Identity 属性按 LDAP 更新。
  3. bob 在 LDAP 中被禁用 → bob 的 LDAP Identity 置 `DISABLED`；bob 已无可用 Identity → `SUSPENDED`（reason `IdpDeprovisioned`）→ 会话/PAT ≤ 60 s 失效、Gateway 拒绝其 ws token 发起的新请求与新连接（已建立的连接待 OQ-054）、工作空间按策略停止（FR-IAM-008）。
  4. 同步结束写运行记录，审计 `idp.sync.completed`（含更新数、停用数、成员身份变更数、冲突数）。
- **异常流**：
  - 1a. LDAP 不可达或分页中途失败 → 本次同步失败，**不做任何停用**；告警；下周期重试（FS-029）。
  - 3a. 拟停用比例超过 `maxDeprovisionRatio` → 中止停用步骤并告警；platform-admin 确认后执行。
  - 2a. carol 在 `platform-backend` 已有 `MANUAL` 成员身份 → 不覆盖，记录冲突。
  - 2b. Team admin 试图移除 alice 的映射成员身份 → `FAILED_PRECONDITION/MEMBERSHIP_MANAGED_BY_IDP`。
  - 3b. bob 另有本地账号 Identity → 仅 LDAP Identity 置 `DISABLED`，bob 保持 `ACTIVE`（OQ-029 decided）。
  - 5a. bob 之后在 LDAP 中被重新启用 → 下次目录同步（或 bob 经 LDAP 登录成功）时 Identity 回到 `ACTIVE`，bob 自动解封（`suspensionSource = IDP_DEPROVISIONED`），工作空间不自动恢复（0.3.6，用户裁决 OQ-029）。
  - 2c. 组被改名导致本次运行拟移除的映射行比例超过 `maxMappingRemovalRatio` → 移除步骤挂起（`MAPPING_REMOVAL_HELD`）并告警，其余更新照常（INV-TEN-018）。
- **后置条件**：平台中的成员身份与停用状态反映 IdP 当前状态；平台未向 IdP 写入任何数据。
- **关联**：FR-IAM-008, FR-IAM-009, FR-IAM-014, FR-TEN-002, INV-TEN-014, INV-TEN-018, ADR-0013, FS-029, FS-049, OQ-029, OQ-030

## UC-024 HR 经 IdP 组获得平台用户管理员并挂起离职员工

- **主角色**：R-PUA（HR）/ R-PA / 系统
- **前置条件**：部署配置 `identity.groupMapping.allowPlatformRoles: true`；platform-admin 为 `corp-oidc` 配置平台角色映射 `hr-ops → platform-user-admin`（FR-IAM-009）；hannah（HR）属于 IdP 组 `hr-ops`；dave 为某 Team 的 `member`；erin 为 `platform-admin`。
- **主流程**：
  1. hannah 经 OIDC 登录 → 登录时同步为其创建 `platform-user-admin` 平台角色绑定（`source=IDP_MAPPING`），审计 `role.binding.granted`。
  2. hannah 在管理员区列出用户，查看 dave 的身份与所属 Team（平台权限目录中的 `user.read`、`team.read.all`，FR-TEN-020）。
  3. hannah 修改 dave 的显示名（`user.update`），并以必填 reason 挂起 dave（`user.suspend`）→ 撤销与停止链路同 UC-015。
  4. 审计事件 actor = hannah，`details.via = {kind: platform, role: platform-user-admin, source: IDP_MAPPING}`。
- **异常流**：
  - 1a. 部署未开启 flag → platform-admin 写入平台映射返回 `FAILED_PRECONDITION/IAM_PLATFORM_ROLE_MAPPING_DISABLED`；可改由 platform-admin 手动授予（`role.assign`）。
  - 1b. platform-admin 试图把 `hr-ops` 映射到 `platform-admin` → `INVALID_ARGUMENT/IAM_GROUP_MAPPING_ROLE_NOT_ALLOWED`。
  - 1c. hannah 被移出 `hr-ops` → 下次登录或目录同步时其平台绑定被删除，授权缓存与访问令牌按 ADR-0017 决策 9 失效。
  - 3a. hannah 试图挂起 erin → `PERMISSION_DENIED/TARGET_PRIVILEGE_EXCEEDS_ACTOR`。
  - 3b. hannah 试图重置 dave 的本地密码或修改其 `primaryEmail` → `403`（不可委派，OQ-038）；试图跨 realm 迁移 dave → `403`：经 IdP 映射获得的平台角色绑定不授予 `user.realm.migrate`，需要迁移能力时由 platform-admin 以 `role.assign` 授予 `MANUAL` 来源的 `platform-user-admin`（0.7.0，ADR-0037 决策 8.3，OQ-086）。
  - 3c. hannah 试图授予任何平台角色（含给自己）→ `403`（无 `role.assign`）。
  - 3d. hannah 试图在任一 Team 中查看或启停工作空间 → `403`（`platform-user-admin` 不含 TEAM 类权限）。
  - 3e. hannah 注销离职员工 frank，而 frank 是 Team `data-lab` 的唯一 owner → `FAILED_PRECONDITION/LAST_OWNER`，`details.teamIds = [data-lab]`；hannah 把列表交给 platform-admin，platform-admin 为 `data-lab` 指定新 owner 后，hannah 再次注销成功（0.3.6，用户裁决，PR-021）。
- **后置条件**：dave 为 `SUSPENDED`；hannah 在任何 Team 中都没有权限；平台未向 IdP 写入任何数据。
- **关联**：FR-ADM-006, FR-IAM-008, FR-IAM-009, FR-TEN-020, FR-TEN-021, FR-TEN-022, INV-TEN-014, INV-TEN-016, ADR-0017, FS-032, OQ-038, OQ-039

## UC-025 运维以附加角色或平台角色管理工作空间（不进入内容）

- **主角色**：R-TO / R-TWO / R-PWO
- **前置条件**：根 Team `platform` 下有子 Team `platform-backend`；oscar 是 `platform` 的直接成员（基础角色 `auditor`）；victor 没有任何 Membership，持有平台角色 `platform-workspace-operator`。
- **主流程**：
  1. `platform` 的 owner 为 oscar 授予附加角色 `workspace-operator`（`member.role.update`，授予上界校验通过）；oscar 在 `platform` 的有效权限 = `auditor` ∪ `workspace-operator`（基础角色与附加角色取并集，FR-TEN-005）。
  2. oscar 停止 `platform-backend` 中他人拥有的一个 `RUNNING` 工作空间（附加角色沿树继承）→ 成功；审计 `details.via = {kind: binding, role: workspace-operator, teamId: platform, inherited: true}`。
  3. oscar 试图打开该工作空间的 IDE、访问其 `team` 端口、修改其端口可见性、修改其停止状态下的设置（class、IDE、环境变量覆盖）或删除它 → `403`（不含 `workspace.access*`、`workspace.port.access.team`、`workspace.port.update`、`workspace.settings.update`（0.4.0，用户裁决 1）、`workspace.delete`）。
  4. victor 在任意 Team 启动一个已停止的工作空间 → 成功（平台角色中的 TEAM 类权限对所有 Team 生效）；查看 Cluster 列表成功；修改 Cluster → `403`。
- **异常流**：
  - 1a. `platform` 的 admin 试图授予 oscar 一个含 admin 不具备权限的自定义角色 → `PERMISSION_DENIED/GRANT_EXCEEDS_GRANTOR`。
  - 1b. 为不是 `platform` 直接成员的用户授予附加角色 → `FAILED_PRECONDITION/MEMBERSHIP_REQUIRED`。
  - 2a. `platform-backend` 设置 `memberInheritance: none` → oscar 的继承附加角色被阻断，步骤 2 返回 `403`。
  - 2b. oscar 被移出 `platform` → 其在 `platform` 的附加角色绑定一并删除（INV-TEN-015），授权缓存与访问令牌失效。
- **后置条件**：工作空间被停止；oscar 与 victor 未获得任何工作空间内容访问。
- **关联**：FR-TEN-005, FR-TEN-014, FR-TEN-020, FR-TEN-021, FR-TEN-022, INV-TEN-013, INV-TEN-015, INV-TEN-016, ADR-0017

## UC-026 Shard/Cluster 排空、计划内退役与丢失处置（管理员迁出路径 P1/MS-02，随 Cluster 退役；多 Shard P1/MS-02，0.6.3，OQ-045 decided）

- **主角色**：R-PA / R-PWO / R-DEV / 系统
- **前置条件**：要退役的是一个 Shard B 时，Cluster 有 ≥ 2 个非 `DECOMMISSIONED` Shard（最后一个 Shard 只能随 Cluster 退役，MS-02 的 Cluster 退役对其 `default` Shard 走同一流程，0.4.0，DQ-24）；Cluster 具备归档前提（Provider `snapshot` 能力与 SnapshotStore）；至少还有一个 `ACTIVE` 的 Cluster/Shard 可供恢复。
- **主流程（计划内退役，0.3.9 用户裁决："在 shard 生命周期的末尾，用户可以归档所有的工作空间并从新的 shard 恢复"；0.4.0 用户裁决：platform-admin 可以强制迁出，owner 不能否决）**：
  1. 管理员 `drain` Shard B（或 Cluster）→ B 为 `DRAINING`：Scheduler 不再向 B 绑定新工作空间（恢复也不选 B）；B 上的工作空间照常启动、停止与访问，期望状态不被改写，不发邮件或 IDE 内通知；控制台工作空间列表、详情页与 CLI（`ws list/get`）显示"所在 Shard 即将退役"，文案按是否具备归档前提区分（FR-RT-015，0.4.0，DQ-23）。
  2. 开发者停止自己在 B 上的工作空间并点击"立即归档"（`ArchiveWorkspace`，FR-WS-006 (b)）→ 归档完成后工作空间为 `ARCHIVED`，与 B 解绑。
  3. 管理员（或持有 `workspace.archive.shard` 的 `platform-workspace-operator`）执行 `ListShardWorkspaces(B)`（`cluster.read`）→ 看到仍绑定的工作空间、owner、状态与退役阻塞原因的分类计数（与 `bound_workspaces` 一致），以及调度范围内没有其他可用 Cluster 的 Team（`confined_team_ids`，先请 Team 管理员调整 `boundClusterIds`）（0.4.0，PR-054、REL-070）。
  4. 管理员执行 `ArchiveShardWorkspaces(B, stop_running=true)`（FR-WS-006 (c)）→ 每个工作空间一个短事务：已停止的（含 `pinned`）与保留卷的 `FAILED` 工作空间写入归档意图（reason `AdminRequested`）；运行中的先停止（会话中断，审计记录 actor）再归档；这些归档意图 owner 不能取消，owner 在完成前启动得到 `FAILED_PRECONDITION/ADMIN_ARCHIVE_PENDING`；响应逐项列出成功、跳过与原因。归档按 UC-020 步骤 2 推进。
  5. 管理员对重试耗尽者执行 `RetryArchive(B)`；对保留期内仍持卷的已删除工作空间执行 `PurgeShardDeletedWorkspaces(B, confirm_shard_id=B, reason)`（`workspace.purge.shard`，只属于 platform-admin）→ GC 立即清除，审计为告警级。
  6. `ListShardWorkspaces(B)` 为空后，管理员 `decommission` B（守卫：无绑定工作空间、作用域内孤儿已登记或清理、非最后一个 Shard）→ 吊销 B 的 Gateway 与 Agent 凭据，停止路由下发；之后可删除 B 的 namespace 与 Helm release。
  7. 开发者之后启动已归档的工作空间 → 从归档恢复到其他 `ACTIVE` Shard（T15）；工作空间带 condition `EndpointChanged`，控制台列表、详情页与 CLI 显示新的 IDE 地址与 SSH 端点并提示重新生成 SSH 配置（0.4.0，DQ-23）。
- **备选 / 异常流**：
  - 1a. 管理员误排空 → Shard 级 `uncordon` B（0.4.0 起 P1），B 回到 `ACTIVE`；Cluster `uncordon` 不改变其 Shard 的状态，须分别 uncordon；已写入的管理员归档意图不撤销（归档对数据安全）。
  - 4a. 对非 `DRAINING` 的 Shard 执行 `ArchiveShardWorkspaces` 或 `PurgeShardDeletedWorkspaces` → `FAILED_PRECONDITION/SHARD_NOT_DRAINING`；执行中途 B 被 `uncordon` → 后续子项不再执行（`NOT_RUN`），已提交的保留。
  - 4b. owner 对管理员写入的待定归档点击"取消归档"或"启动" → `FAILED_PRECONDITION/ADMIN_ARCHIVE_PENDING`，控制台说明"平台管理员正在迁移此工作空间，完成后启动会在新 Shard 恢复"；owner 仍可删除工作空间。
  - 4c. Cluster 不具备归档前提 → 立即归档返回 `FAILED_PRECONDITION/ARCHIVE_UNAVAILABLE`，`ArchiveShardWorkspaces` 跳过并在逐项结果中列出（阻塞原因 `ARCHIVE_UNAVAILABLE`）；管理员先配置 SnapshotStore，再重新执行。
  - 4d. 归档重试耗尽（`ArchiveFailed(RetryExhausted)`）→ 阻塞原因 `RETRY_EXHAUSTED`；修复存储后执行 `RetryArchive`。
  - 5a. 有工作空间带 `StopUnconfirmed`/`DeleteUnconfirmed`/`VolumeStillAttached`（阻塞原因 `MANUAL_INTERVENTION`）→ 按 runbook 人工处置后继续。
  - 6a. **不受支持的做法**：管理员试图通过断开或停止 B 的 Agent、等待失联超过阈值后强制退役来"完成"退役 → 平台不把它作为退役手段：强制退役会让 B 上全部卷数据丢失；`DRAINING` Shard 的 `AgentUnreachable` 告警附带"这不是退役手段"的说明，强制退役确认页显示将丢失卷数据的工作空间数并指向管理员迁出路径（FR-RT-015，FS-057）。
  - 8a. Shard B 真正永久丢失（namespace 被回收、权限被吊销且无法恢复）→ B 的 Agent 连续失联超过 `runtime.forceDecommissionAfter` 后，管理员确认数据丢失并 `force-decommission` B（失联未超过阈值时被拒）：B 上的工作空间按 SMR-09 处置（管理 RPC 只写期望状态，协调器推进 `phase`），多数转为 `FAILED(ShardLost)`，**不自动采用归档快照**；owner 经邮件收到通知（FR-OBS-010），并在控制台看到原因与可用快照列表；同 Cluster 其他 Shard 的工作空间不受影响。
  - 8b. 开发者之后启动 `FAILED(ShardLost)` 的工作空间 → `FAILED_PRECONDITION/RECOVERY_SOURCE_REQUIRED`，界面列出该工作空间的快照及其时间；开发者选择某个快照（T25）或选择空卷重新开始（T18，不重新拉取代码）。
- **后置条件**：B 为 `DECOMMISSIONED`；无工作空间绑定 B；迁出的工作空间的旧 IDE 地址、SSH 端点与已分享的 team 端口链接失效，旧地址返回不含工作空间信息的通用 404 提示。
- **关联**：FR-RT-009, FR-RT-015, FR-WS-006, FR-NET-011, INV-RT-010, SM-Shard, ADR-0018

## UC-027 应急轮换签名密钥并吊销全部会话（0.3.7 新增，PR-033）

- **主角色**：R-PA（兼部署者）；参与者：全体用户、R-PAU（审计员）
- **前置条件**：怀疑会话或工作空间访问 token 的签名私钥泄露；执行者能在部署环境中运行 `idekube-platform`（持有 DB、KEK 与平台配置文件的访问权）。
- **主流程**：
  1. 运维执行 `idekube-platform admin keys rotate --revoke-all`。
  2. 子命令先把审计事件同步写入本地审计文件 L0（FR-OBS-009；actor 类型 `OPERATOR`，`<OS 用户>@<主机名>`，命令参数不含机密），DB 可用时同时写 L1；写入成功后才生效（FR-ADM-008）。
  3. 生成新签名密钥并发布到 JWKS；全体用户的会话与访问令牌失效（FR-ADM-008、identity spec §9）；Gateway 刷新 JWKS 后，以旧密钥签发的工作空间访问 token 对新请求与新连接被拒。
  4. 用户下次访问控制台时重新登录，访问工作空间时经一次重定向重新获取工作空间访问 token。
  5. 审计员按 actor `OPERATOR` 检索到本次操作，并按时间关联此后的重新登录事件。
- **异常流**：
  - 2a. 本地审计目录不可写（如只读根文件系统的容器）→ 子命令不执行、非零退出；运维按配置优先级把 L0 目录指向可写路径后重试；是否为应急场景另设旁路由用户决定（OQ-061）。
  - 3a. 已建立的 IDE WebSocket、SSH 会话与 CLI 隧道不会被主动断开（FR-IAM-008，OQ-054 第 1 项），持续到连接结束或工作空间停止；运维如需立即切断，可停止相关工作空间。
  - 3b. 部分 Gateway 副本与控制面断连、未刷新 JWKS → 这些副本在恢复连接前仍接受旧 token（明示风险，与撤销列表停止更新相同，FS-013）。
- **后置条件**：旧密钥签发的会话与工作空间访问 token 不能用于新请求；本次操作在 L0（及 L1）中可追溯。**不受影响的凭据**（0.3.8，PR-043）：PAT（只存哈希、不经签名私钥）、用户 SSH 公钥、Agent 与 Gateway 的服务凭据、SCM 授权 token 与镜像仓库凭据仍然有效；如怀疑它们也已泄露，需另行处置——PAT 由用户本人撤销，或由持有 `user.suspend` 者挂起相关用户（挂起即撤销其 PAT）；Agent 凭据经 `RotateShardAgentCredential` 轮换（0.6.3 起 Gateway 无服务凭据）；SCM 授权由用户在 SCM 侧撤销。
- **关联**：FR-ADM-008, FR-IAM-004, FR-IAM-008, FR-OBS-009, NFR-SEC-002, G-008, UG-05, AC-ADM-008, FS-013

## UC-028 平台管理员定义与弃用 WorkspaceClass（0.3.8 新增，PR-036）

- **主角色**：R-PA；参与者：R-TA、R-DEV
- **前置条件**：平台已部署（UC-001）；至少一个 Cluster 已注册（UC-003），其 Provider 已声明 WorkspaceClass 扩展字段的键白名单 `providerExtensionKeys`。
- **主流程**：
  1. 管理员在控制台管理员区的"WorkspaceClass"页创建 `large`：CPU 与内存的 request/limit、持久卷大小、可选的 `providerExtensions`（如 `kubernetes.nodeSelector`）与 `priceHint`（`workspaceclass.manage`，FR-ADM-002、FR-WS-007）。
  2. 系统校验 `providerExtensions` 的键都在 Provider 声明的白名单内，保存为 `ACTIVE`，审计 `workspace_class.created`。
  3. Team 管理员在 Team 设置中把 `allowedWorkspaceClassIds` 设为 `[small, large]`、`defaultWorkspaceClassId = small`（FR-TEN-008）。
  4. 开发者创建工作空间时只看到 `small` 与 `large`（`ListWorkspaceClasses` 按 Team 有效设置过滤），选择 `large` 创建（UC-005 步骤 1）。
  5. 之后管理员把 `large` 置为 `DEPRECATED`：响应与确认页列出以它为默认值或在允许列表中的 Team、覆盖它的 Project 与引用它的工作空间数；已有工作空间照常启动，新的引用（创建、Team 设置、Project 覆盖）不能再选择它（FR-ADM-002，0.3.9，PR-044）。
- **异常流**：
  - 2a. `providerExtensions` 含 Provider 未声明的键 → `400`，不保存。
  - 3a. Team 设置新引用不存在或已 `DEPRECATED` 的 class → `400`；只修改其他字段时，已有的对弃用 class 的引用不阻止保存（0.3.9，PR-044）。
  - 4a. 以未被允许或已 `DEPRECATED` 的 class 创建 → `INVALID_ARGUMENT/WORKSPACE_CLASS_NOT_ALLOWED` / `WORKSPACE_CLASS_DEPRECATED`。
  - 4b. Team 的默认 class 已弃用，开发者不选 class 创建 → `INVALID_ARGUMENT/WORKSPACE_CLASS_DEPRECATED`，`details.source = TEAM_DEFAULT` 并注明来源 Team，控制台提示联系 Team 管理员（0.3.9，PR-044）。
  - 5a. 删除未弃用的 class，或仍被工作空间（含保留期内已删除者）、Team 设置或 Project 引用的 class → `FAILED_PRECONDITION/WORKSPACE_CLASS_IN_USE`（FR-ADM-002）。
- **后置条件**：class 可被允许的 Team 使用；定义、修改、弃用与删除都可在审计中追溯（`workspace_class.created|updated|deprecated|deleted`）。
- **关联**：FR-ADM-002, FR-WS-007, FR-TEN-008, AC-ADM-002, AC-WS-007

## UC-029 Team 管理员与开发者配置环境变量（含受限变量名被拒）（0.3.8 新增，PR-036）

- **主角色**：R-TA、R-DEV
- **前置条件**：Team `platform-team` 存在；平台配置的受限名单 `workspace.envPolicy.restrictedNamePatterns` 为默认清单（workspace spec §6）。
- **主流程**：
  1. Team 管理员在 Team 设置的"环境变量"页添加 Team 级变量 `SERVICE_URL=https://api.internal`，以及 `secret: true` 的 `SENTRY_DSN`（保存后不回显）（`envvar.team.manage`，FR-WS-008）。
  2. 开发者在个人设置中添加用户级 `secret` 变量 `NPM_TOKEN`，限定仓库模式 `acme/*`。
  3. 开发者启动工作空间：变量按 Project > Team > User 的优先级合并后注入进程环境；`secret` 变量只经 Agent → Supervisor 的内存通道下发，不出现在 Pod spec、Secret 对象或 API 响应中（NFR-SEC-010）。
  4. 开发者在终端中能看到三个变量；控制台与 API 中 `secret` 变量只显示名称。
- **备选 / 异常流**：
  - 1a. Team 管理员写入 `ld_preload=…`、`HTTPS_PROXY=…` 或 `NODE_OPTIONS=…`（受限名单不区分大小写）→ `INVALID_ARGUMENT/ENV_VAR_NAME_RESTRICTED`，提示这类变量只能由用户本人以用户级设置。
  - 1b. 页面说明 Team 级环境变量不是安全边界：即使 Team 设置 `allowAdminAccess=false`，它们也会在成员工作空间中生效，并可能影响成员工作空间内的个人凭据（FR-WS-008 的残余影响）。
  - 2a. 开发者以用户级写入 `HTTPS_PROXY` → 成功（只作用于本人的工作空间）。
  - 3a. 受限名单扩展前写入的 Team 级受限变量 → 启动时被过滤，`ResolvedConfig.warnings` 与控制台注明。
  - 3b. Team 级与用户级变量同名 → Team 级覆盖（优先级 [Assumption]，FR-WS-008）。
- **后置条件**：变量按作用域生效；写入与删除产生审计 `envvar.created|updated|deleted`。
- **关联**：FR-WS-008, FR-TEN-008, NFR-SEC-010, AC-WS-008, AC-WS-026

## UC-030 Team 管理员建立 Project，开发者从 Project 创建工作空间（0.3.8 新增，PR-036）

- **主角色**：R-TA、R-DEV
- **前置条件**：平台管理员已配置 GitHub SCM 连接；开发者已授权该连接（FR-SCM-002）。
- **主流程**：
  1. Team 管理员创建 Project `app`：`repositoryUrl = https://github.com/acme/app`、`defaultBranch = main`、配置覆盖（class `large`、IDE `vscode-web`、Project 级环境变量 `APP_ENV=dev`）（`project.create`，FR-SCM-003）。
  2. 开发者在 Project 页点击"创建工作空间"；控制台显示将要应用的配置覆盖。
  3. 系统创建 `source.type = PROJECT` 的工作空间并记录 `projectId`；其 `source` 取 Project 当时的 `repositoryUrl` 与 `defaultBranch`，只在第一次启动时用于拉取代码，此后不可更改（FR-WS-024 (1)）；启动时按"平台默认 → Team 设置 → Project 覆盖 → `.idekube.yaml` → 工作空间自身的设置"合并配置（workspace spec §5.4），之后同 UC-005 步骤 3~7。
- **备选 / 异常流**：
  - 1a. Project 覆盖中的环境变量名命中受限名单（如 `PYTHONPATH`）→ `INVALID_ARGUMENT/ENV_VAR_NAME_RESTRICTED`（FR-WS-008）。
  - 2a. 开发者未授权该 SCM 连接 → 提示先授权；仓库无权限 → `FAILED/reason=RepositoryAccessDenied`。
  - 3a. Project 覆盖的 class 不在 Team 允许列表 → `INVALID_ARGUMENT/WORKSPACE_CLASS_NOT_ALLOWED`。
  - 3b. Project 级变量与用户级变量同名 → Project 级覆盖（优先级 [Assumption]）。
  - 4a. Team 管理员之后修改 Project 的 IDE 覆盖与 Project 级环境变量 → 运行中的工作空间不受影响，开发者的工作空间在下次启动时使用新值；修改 Project 的 `repositoryUrl` 或 `defaultBranch` → 已有工作空间的来源不变，只有此后从该 Project 创建的工作空间使用新仓库；审计 `project.updated{changedKeys}`（FR-WS-024 (1)(3)，0.3.9 用户裁决）。
  - 4b. 开发者在工作空间停止时修改其 IDE 或 class（`UpdateWorkspaceSettings`，`workspace.settings.update`）→ 下次启动时生效；工作空间运行中或有待执行的转换时修改 → `FAILED_PRECONDITION/WORKSPACE_NOT_STOPPED`（FR-WS-024 (2)，P2）。
  - 4c. Team 管理员修改 Project 覆盖的 class，新 class 不被部分已有工作空间所在 Cluster 支持 → `FAILED_PRECONDITION/SETTING_CONFIRMATION_REQUIRED`，响应列出受影响与不被支持的数量；确认后写入；这些工作空间的详情显示"下次启动的 class：xlarge（来自 Project app）"，下次启动返回 `FAILED_PRECONDITION/WORKSPACE_CLASS_NOT_SUPPORTED` 且错误详情指明来源为 Project（0.4.0，PR-055、REL-074）。
- **后置条件**：工作空间继承 Project 的配置；审计 `project.created`、`workspace.create`。
- **关联**：FR-SCM-003, FR-SCM-002, FR-WS-001, FR-WS-008, FR-WS-011, FR-WS-024, AC-SCM-003, AC-WS-026, AC-WS-028

## UC-031 平台管理员发布模板版本、撤回版本与弃用模板（0.5.0 新增，ADR-0025；0.6.0 按补充 0.6.0 改写；0.6.3 按补充 0.6.3 改写：只写 slug 为 LATEST）

- **主角色**：R-PA（持有不可委派的 `workspacetemplate.manage`）；R-TA、R-DEV 受影响
- **前置条件**：所需的 idekube-container 镜像版本已通过契约一致性测试（AC-RT-030）；镜像仓库在平台白名单内（FR-ADM-003）。
- **主流程**：
  1. 平台管理员创建模板 `coder-conda`，发布版本 `2.0.0`：镜像 `ghcr.io/idekube-project/idekube-container-coder:conda-v1.2.0`（平台解析并记录 digest）、服务（`coder` 3000 `/coder/` 为入口、`ssh`）、支持的 IDE（`vscode-web`、`terminal`、`jetbrains-gateway`）、最低要求（1 核 / 2 GiB / 10 GiB，amd64/arm64）、可覆盖参数（`shell`、`userUID`）（`workspacetemplate.manage`）。
  2. Team 管理员把 `coder-conda@2` 设为 Team 默认模板并加入允许列表（`team.update`，FR-TEN-008）；开发者创建工作空间（UC-005）：选择 Team 默认时继承 `coder-conda@2`；自己选择模板而未指定版本时引用为 `coder-conda`（LATEST，原样保存，每次启动跟随最新 `ACTIVE` 版本，可跨主版本）。
  3. 镜像发布安全更新，平台管理员发布 `2.1.0`（版本号必须大于已发布的全部版本）；引用 `@2` 与只写 `coder-conda` 的工作空间在控制台显示"下次启动将从 2.0.0 升级到 2.1.0"与版本说明，运行中的实例不受影响；下次启动使用 `2.1.0`。不想升级的开发者在启动前把引用精确固定为 `coder-conda@2.0.0`（当前版本，不是降级）。
- **备选 / 异常流**：
  - 1a. 镜像标签为 `stable`、`latest` 或带 `-staging` → `INVALID_ARGUMENT/WORKSPACE_TEMPLATE_IMAGE_TAG_NOT_PINNED`。
  - 1b. 声明 `securityProfile: PRIVILEGED`（如 `featured/dind`）→ `INVALID_ARGUMENT/SECURITY_PROFILE_UNSUPPORTED`（OQ-070）。
  - 1c. 发布的版本号不大于已有版本 → `INVALID_ARGUMENT/WORKSPACE_TEMPLATE_VERSION_NOT_INCREASING`；镜像 `health.json` 的服务表与 `services[]` 不一致 → `INVALID_ARGUMENT/WORKSPACE_TEMPLATE_SERVICES_MISMATCH`。
  - 3a. `2.1.0` 被发现有缺陷 → 平台管理员先发布修复版本 `2.1.1`（内容可以与 `2.0.0` 相同），再撤回 `2.1.0`；没有更高的修复版本时撤回被拒（`FAILED_PRECONDITION/WORKSPACE_TEMPLATE_FIX_REQUIRED`）。引用 `@2` 的工作空间下次启动使用 `2.1.1`（向前，不回退）；精确固定在 `2.1.0` 的工作空间启动返回 `FAILED_PRECONDITION/WORKSPACE_TEMPLATE_VERSION_WITHDRAWN`，控制台给出"改用修复版本 2.1.1"的一键出口（UC-005 4b）。
  - 3b. 新版本 `2.2.0` 把最低内存提高到 4 GiB，而有工作空间的 class 只有 2 GiB → 发布返回 `FAILED_PRECONDITION/WORKSPACE_TEMPLATE_PUBLISH_CONFIRMATION_REQUIRED{affectedWorkspaces, affectedTeams}`；平台管理员确认后发布（或改为发布新的主版本 `3.0.0`：浮动引用 `@2` 不会自动跨主版本，但只写 slug 的工作空间会跟随——发布确认页同时给出"将有 N 个工作空间在下次启动时升级到新主版本"，受影响数包含它们）。受影响的工作空间下次启动时得到 `WORKSPACE_TEMPLATE_CLASS_INCOMPATIBLE` 与自助出口（换用 class 或固定到当前版本）。
  - 3c. 弃用模板 → 响应列出以它为默认或在允许列表中的 Team、覆盖它的 Project 与引用它的工作空间数；新的创建与设置不能再选择它（`WORKSPACE_TEMPLATE_DEPRECATED`），已有工作空间照常启动并显示 `WorkspaceTemplateDeprecated`。
  - 3d. 删除仍被引用的模板 → `FAILED_PRECONDITION/WORKSPACE_TEMPLATE_IN_USE`。
  - 2a. Team 需要定制镜像（内部 CA、代理）→ 平台管理员可以派生镜像发布模板（发布闸门不变：契约一致性测试、不可变标签 + digest、白名单仓库），但派生镜像不在支持承诺内（OQ-078 closed，0.6.3）；Team 管理员不能发布模板（OQ-077）。
  - 3e. 平台管理员发布 `3.0.0`（主版本）→ 只写 `coder-conda` 的工作空间在控制台、CLI `ws start` 与启动页看到区别于次版本的提示"下次启动将升级到 3.0.0（主版本）"，并可一键固定为 `coder-conda@2.1.1`（当前版本）；以 `3.0.0` 启动过之后再改为 `@2` → `FAILED_PRECONDITION/WORKSPACE_TEMPLATE_VERSION_DOWNGRADE`（不降级，ADR-0025 补充 0.6.3）。
- **后置条件**：审计 `workspace_template.created`、`workspace_template.version_published|version_withdrawn`、`workspace_template.deprecated|deleted`（0.6.0 统一写法，PR-071）。
- **关联**：FR-WS-025, FR-WS-024, FR-TEN-008, FR-TEN-020, FR-ADM-003, AC-WS-031, AC-WS-032, AC-WS-034

## UC-032 数据库故障切换或从备份恢复之后（0.5.0 新增；0.6.0 按 ADR-0030 重写；0.6.1 世代变更不自动作废会话，ADR-0033；0.6.3 对账前拒绝新建/启动/恢复，ADR-0036）

- **主角色**：系统；R-PA（兼任平台侧运维子命令的执行者，FR-ADM-008）与运维/部署者（数据库与个别集群的处置）；R-DEV 受影响
- **前置条件**：KEK 可用；对象存储与集群不随数据库回退。
- **场景 A：故障切换或 PITR 到故障前（丢失窗口为秒到分钟，无人值守）**
  1. 主库故障，异步副本被提升（或运维把数据库 PITR 到故障前的最新时间点）。
  1a. 计划内切换（Patroni `switchover`、CloudNativePG 切换主库）同样适用以下步骤，不需要事先告知平台。
  2. server/controller 的下一条数据库连接发现数据库时间线变化 → 在服务任何请求之前自动执行世代变更（FR-ADM-009 (2)）：读取方回到全量快照，各 Shard 与 SnapshotStore 标为未对账，基于时间的删除顺延；平台管理员收到告警、控制台横幅与邮件；会话与 token 不被自动作废。
  3. Gateway 与 server 收到新世代的全量快照，把丢失的撤销条目提交回来，server 重新写入；涉及用户与 Team 的条目列为"需复核的主体"（FR-ADM-009 (3)）。声明目录同步的 IdP 立即完成一次同步。
  4. 各 Shard 的 Agent 以新世代完成完整 Resync，并停止、删除其中恢复点之后启动而 DB 中无记录的实例（数据保留在卷上），各 Store 完成完整列举后，该范围的删除自动恢复、启动守卫解除；全部范围完成后 SM-PlatformRecovery 回到 `NORMAL`。
  5. **开发者视角**：正在使用的 IDE 与 SSH 连接不中断，不需要重新登录；在所在 Shard 完成对账前（通常为分钟级），新建、启动与恢复工作空间返回"该集群正在完成数据库恢复后的核对"（`UNAVAILABLE/SHARD_RECONCILING`，可重试；0.6.3，OQ-067 decided，ADR-0036）。
- **场景 B：回退到旧状态（从数小时或数天前的备份恢复）**
  1. 主库数据损坏，部署方决定恢复到 2 小时前的时间点（或从 `pg_dump` 恢复到一个新的数据库）；不需要事先停止 Gateway 与 Agent。
  2. 数据库身份变化 → 同场景 A 的步骤 2~4 自动发生。
  3. 运维执行 `idekube-platform admin recovery begin --restore-point <time> --reason "主库损坏"`（显式声明恢复点，覆盖估计值；丢失窗口超过撤销保留期时须选择 `--revoke-all-pats` 或 `--keep-pats --reason`）；平台管理员根据恢复点之后发生过的撤销与挂起，决定是否加 `--revoke-sessions`（或之后在控制台恢复页按下"全员重新登录"，即 `admin recovery revoke-sessions`），让所有人重新登录（ADR-0033）。原地恢复（`pg_restore --clean` 到同一数据库）时这一步是**必需**的，它触发世代变更。
  4. `admin recovery report`（或控制台的恢复页）查看：需复核的主体、无记录的卷与快照对象、带 `RecoveryReviewRequired` 的工作空间、期限被顺延的对象。平台管理员逐个复核主体（必要时重新挂起、撤销角色），收养或保留无记录对象（FR-STO-009）；恢复点之后创建的工作空间经"收养并重建"交还给 owner，owner 收到邮件（P1，MS-02；MS-01 按 runbook 导出数据）。
  5. 开发者视角同场景 A（管理员执行了 `revoke-sessions` 时需要重新登录一次）；此外，恢复点之后所做的变更（新建的工作空间、修改的设置、创建的 PAT）需要当事人重做或等待管理员交还。
- **异常流**：
  - B2a. 恢复点之后某 Shard 的 Agent 凭据被轮换过 → 该 Shard 的 Agent 认证失败；运维/部署者为该 Shard 执行 `regenerate-shard-registration-token` 并更新该集群上 Agent 的部署（只涉及这一个集群；其他集群不需要任何操作）；在此之前该 Shard 未对账（其上的自动删除暂停），运行中的工作空间不受影响。集群确认丢失时按 UC-026 强制退役。
  - B2b. 恢复点之后曾因泄漏吊销某个服务凭据 → 该吊销已随回退丢失；运维按 runbook 重新吊销。
  - B4a. 运维需要更长的人工核对时间 → `admin recovery hold --reason` 暂停全部自动删除，核对完成后 `release`。
  - 任何时刻：无记录的卷与快照对象都不会被自动删除（ADR-0027）。
- **后置条件**：管理员执行 `revoke-sessions` 时，恢复点之后被撤销的会话、短期 token 不会复活（不执行时可能复活，所有者接受）；仍在读取方中的撤销条目被回灌，其余收紧变更列入复核清单；无数据被自动删除；审计 `platform.db.generation_changed`、`iam.revocation.reapplied`、`platform.recovery.reconciled`。
- **关联**：FR-ADM-008, FR-ADM-009, FR-STO-008, FR-STO-009, FR-IAM-008, NFR-OPS-004, FS-051, FS-058, AC-ADM-010, AC-ADM-011, AC-NFR-OPS-004

---

## 用例 ↔ 角色覆盖矩阵

| 用例 | R-PA | R-PAU | R-TO | R-TA | R-TM/DEV | R-TAU | 系统 | R-PLG | R-PUA | R-PWO | R-TWO |
|---|---|---|---|---|---|---|---|---|---|---|---|
| UC-001 | ✓ | | | | | | | | | | |
| UC-002 | | | | | ✓ | | ✓ | | | | |
| UC-003 | ✓ | | | | | | ✓ | | | | |
| UC-004 | | | ✓ | ✓ | | | | | | | |
| UC-005 | | | | | ✓ | | ✓ | | | | |
| UC-006 | | | | | ✓ | | ✓ | | | | |
| UC-007 | | | | ✓ | ✓ | | ✓ | | | | |
| UC-008 | | | | | ✓ | | | | | | |
| UC-009 | | | | | ✓ | | | | | | |
| UC-010 | | | | | ✓ | | | | | | |
| UC-011 | | | ✓ | ✓ | ✓ | | | | | | |
| UC-012 | | ✓ | | | | ✓ | | | | | |
| UC-013 | ✓ | | | | ✓ | | ✓ | | ✓ | | |
| UC-014 | ✓ | | | | ✓ | ✓ | | | | | |
| UC-015 | ✓ | | | | | | ✓ | | ✓ | | |
| UC-016 | | | | | ✓ | | ✓ | | | | |
| UC-017 | | | | | | | | ✓ | | | |
| UC-018 | ✓ | | | | | | ✓ | | | | |
| UC-019 | | | ✓ | | | | ✓ | | | | |
| UC-020 | ✓ | | | | ✓ | | ✓ | | | | ✓ |
| UC-021 | | | ✓ | ✓ | ✓ | | | | | | |
| UC-022 | | | ✓ | | ✓ | | ✓ | | | | |
| UC-023 | ✓ | | | ✓ | ✓ | | ✓ | | | | |
| UC-024 | ✓ | | | | | | ✓ | | ✓ | | |
| UC-025 | | | ✓ | | | | | | | ✓ | ✓ |
| UC-026 | ✓ | | | | ✓ | | ✓ | | | ✓ | |
| UC-027 | ✓ | ✓ | | | ✓ | | ✓ | | | | |
| UC-028 | ✓ | | | ✓ | ✓ | | | | | | |
| UC-029 | | | | ✓ | ✓ | | ✓ | | | | |
| UC-030 | | | | ✓ | ✓ | | ✓ | | | | |
| UC-031 | ✓ | | | ✓ | ✓ | | | | | | |
| UC-032 | ✓ | | | | ✓ | | ✓ | | | | |
