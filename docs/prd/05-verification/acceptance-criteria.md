# 验收标准

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 验收标准 |
| 状态 | Draft |
| 版本 | 0.3.5 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [../01-requirements/functional-requirements.md](../01-requirements/functional-requirements.md), [../01-requirements/non-functional-requirements.md](../01-requirements/non-functional-requirements.md), [../02-domain/invariants.md](../02-domain/invariants.md), [../04-subsystems/](../04-subsystems/identity/spec.md) |

> 格式：AC-<MOD>-xxx | 对应需求 | Given / When / Then | 验证方法（AT 自动化 / IT 集成 / PT 性能 / CT 混沌 / ST 安全 / MT 手动）| 里程碑。
> 每条 P0 FR 至少一条 AC；NFR 的数值阈值均为 `[Assumption]`，验证方法即为测得实际值后与用户确认阈值。
> 所有涉及可配置默认值（超时、保留期、周期、阈值）的 AC 一律以测试注入值验证行为，**不断言默认值本身**（A-012）。
> 0.3.5 变更（ADR-0019）：AC-RT-011、AC-ADM-001、AC-PLG-002 中的命令与二进制名改为 `idekube-platform all-in-one`、`idekube-platform config validate`、`idekube-platform` 二进制；验收内容不变。
> 0.3.4 变更（ADR-0018）：新增 AC-RT-014~019、AC-NFR-SCA-006、AC-NFR-AVL-008、AC-NFR-SEC-011、AC-NFR-ISO-003、AC-INV-RT-002；改写 AC-WS-021、AC-RT-003/004/005/008/012/013、AC-NET-011（多 Shard 移至 MS-03）、AC-STO-008、AC-NFR-SEC-010、AC-INV-WS-001。
> 0.3.3 变更（ADR-0017）：新增 AC-TEN-009/020/021/022、AC-IAM-015、AC-INV-TEN-004；改写 AC-TEN-003/004/005/014、AC-ADM-006、AC-INV-TEN-002。

## IAM

| ID | 需求 | Given / When / Then | 方法 | MS |
|---|---|---|---|---|
| AC-IAM-001 | FR-IAM-001 | Given 配置 `local` + `oidc` 两个 IdP，When 访问 `/auth/providers`，Then 返回两个条目且顺序与 `order` 一致；禁用其一后不再出现 | IT | MS-01 |
| AC-IAM-002 | FR-IAM-002 | Given 核心代码树，When 运行依赖检查，Then `internal/core/**` 无对 `plugins/identity/**` 的 import；一个仅实现 `identity.provider.v1` 的 mock 插件可完成登录 | AT | MS-01 |
| AC-IAM-003 | FR-IAM-003 | Given 用户 A 已通过 OIDC 登录（邮箱 a@x），IdP B `linkByEmail: true`，When A 通过 B 登录且邮箱相同已验证，Then 不新建 User，A 拥有 2 个 Identity；`linkByEmail: false` 时新建 User | AT | MS-01 |
| AC-IAM-004 | FR-IAM-004 | Given 有效会话，When 空闲超过 `refreshIdleTTL`，Then 刷新返回 401；When 用户撤销会话，Then ≤ 1 s 内后续请求 401 | AT | MS-01 |
| AC-IAM-005 | FR-IAM-005 | Given 创建 scopes=`[workspace.read]` 的 PAT，When 用它调用 `StartWorkspace`，Then 403 `IAM_SCOPE_INSUFFICIENT`；明文仅在创建响应出现一次 | AT | MS-01 |
| AC-IAM-006 | FR-IAM-006 | Given local 账号，When 连续 5 次错误密码，Then 第 6 次返回 `IAM_ACCOUNT_LOCKED` 且 15 min 后恢复；密码不满足策略时创建拒绝 | AT | MS-01 |
| AC-IAM-007 | FR-IAM-007 | Given `allowedEmailDomains: [x.com]`，When y.com 邮箱首登，Then 403 `IAM_EMAIL_DOMAIN_NOT_ALLOWED` 且无 User 创建；x.com 首登创建 User + 个人 Team | AT | MS-01 |
| AC-IAM-008 | FR-IAM-008 | Given 用户有活跃会话、PAT 与 RUNNING 工作空间，When admin 挂起，Then ≤ 60 s 内会话/PAT 失效、Gateway 拒绝其 ws cookie、工作空间进入 STOPPING | IT | MS-01 |
| AC-IAM-009 | FR-IAM-009, INV-TEN-014 | Given 组映射 `g1 → team-a/member`、`g2 → team-a/admin`，When 用户以 groups=[g1] 登录，Then 成为 team-a 的 member（`source=IDP_MAPPING`，`sourceProviderId`=该 IdP）；groups=[g1,g2] 再登录 → admin；groups=[] 再登录 → 该映射成员身份被移除；已有 `MANUAL` 成员身份的用户不被修改且记录冲突；对映射行调用 RemoveMember/UpdateMemberRole → 409 `MEMBERSHIP_MANAGED_BY_IDP`；配置映射角色 `owner` → 400 `IAM_GROUP_MAPPING_ROLE_NOT_ALLOWED` | AT | MS-02 |
| AC-IAM-011 | FR-IAM-011 | Given 添加 ed25519 公钥，When 用对应私钥 SSH，Then 认证通过；删除后拒绝 | IT | MS-01 |
| AC-IAM-012 | FR-IAM-012 | Given Supervisor 实例 token，When 用它调用其他实例的上报接口，Then 403；Agent token 不能上报其他 clusterId | ST | MS-01 |
| AC-IAM-013 | FR-IAM-013 | When 执行登录成功/失败/登出/PAT 创建，Then `audit_events` 各出现对应 action | AT | MS-01 |
| AC-IAM-014 | FR-IAM-014, UC-023, FS-029 | Given 声明 `supports_directory_sync` 的 mock 目录插件，When 触发目录同步：(1) 组变化后映射成员身份按目录更新、Identity 属性更新且 `primaryEmail` 不变；(2) 目录中禁用一个仅有该 Identity 的用户 → Identity `DISABLED`、User `SUSPENDED`（`IdpDeprovisioned`），≤ 60 s 内其会话/PAT 失效；(3) 插件流中途返回错误 → 运行 `FAILED`，无任何 Identity 被停用；(4) 拟停用比例超过阈值（测试注入）→ 运行 `DEPROVISION_HELD`、无停用，platform-admin 确认后执行；(5) 目录恢复该用户后 Identity 回到 `ACTIVE`、User 仍 `SUSPENDED`；(6) 不支持目录同步的 IdP 签发的会话在 `sessionMaxAge`（测试注入）后刷新失败；(7) 平台未向插件发起任何写操作 | AT, IT | MS-02 |
| AC-IAM-015 | FR-IAM-009, INV-TEN-014, ADR-0017 | (1) 静态配置 `allowPlatformRoles=false` 时写入平台映射 → `409 IAM_PLATFORM_ROLE_MAPPING_DISABLED`；(2) 开启后配置 `g-hr → platform-user-admin`，用户以 groups=[g-hr] 登录 → 获得该平台角色绑定（`source=IDP_MAPPING`，`sourceProviderId`=该 IdP），groups=[] 再登录 → 绑定被删除；(3) 映射到 `platform-admin` 或含 `role.assign` / `role.manage` 的角色 → `400 IAM_GROUP_MAPPING_ROLE_NOT_ALLOWED`；(4) 对映射绑定调用 `RevokePlatformRole` → `409 ROLE_BINDING_MANAGED_BY_IDP`；(5) 映射规则带 `additionalRoles: [workspace-operator]` → 用户获得该附加角色绑定；用户在该 Team 已有 `MANUAL` 成员身份时附加角色仍被附加，基础角色冲突照常记录；(6) flag 由开改关并重启 → 已有映射平台绑定不参与授权（403），该用户下次登录后绑定被删除；(7) 测试直接向库写入 `IDP_MAPPING` 来源的 `platform-admin` 绑定，或在映射角色中加入 `role.assign` → 判定忽略/剔除（403）；(8) 目录同步路径与登录路径结果一致 | AT | MS-03 |

## TEN

| ID | 需求 | Given / When / Then | 方法 | MS |
|---|---|---|---|---|
| AC-TEN-001 | FR-TEN-001 | When 创建 slug `platform-team`，Then 创建者为 owner；重复 slug → 409；`admin` 保留字 → 400 | AT | MS-01 |
| AC-TEN-002 | FR-TEN-002 | Given admin 身份，When 将成员设为 owner，Then 403 `ROLE_ESCALATION_DENIED`；移除拥有 RUNNING 工作空间的成员（policy=stop），Then 其工作空间 STOPPING | AT | MS-01 |
| AC-TEN-003 | FR-TEN-003, FR-TEN-021, INV-TEN-016 | 对权限矩阵每个 (基础角色, 权限) 组合生成测试：允许项返回 2xx，禁止项返回 403；auditor 不能打开 IDE；admin 把成员改为 owner、修改或移除 owner 的角色 → `403 GRANT_EXCEEDS_GRANTOR`（授予上界对基础角色的推论） | AT | MS-01 |
| AC-TEN-004 | FR-TEN-004, FR-TEN-020, INV-TEN-017 | Given platform-auditor，When 读取任意 Team 审计，Then 200；When 创建 Cluster，Then 403。对 FR-TEN-020 目录中每个 (`platform-admin` / `platform-auditor`, 权限) 组合生成测试：允许项 2xx、禁止项 403；platform-admin 在任意 Team 执行 owner 级操作成功（`workspace.access.any` 仍要求 `allowAdminAccess`）；只有 platform-admin 能授予 platform-admin（其他人 `403 GRANT_EXCEEDS_GRANTOR`）；撤销或挂起最后一个 `ACTIVE` platform-admin → `409 LAST_PLATFORM_ADMIN`，两个 platform-admin 并发互相撤销恰好一个成功 | AT | MS-01 |
| AC-TEN-005 | FR-TEN-005 | Given 用户在 team-a 为 owner、team-b 为 auditor，When 在 team-b 创建工作空间，Then 403；team-a 成功；`GetEffectiveRole(team-b)` 返回基础角色 `auditor` 且授予来源仅含 `GRANT_KIND_BASE`（附加角色叠加见 AC-TEN-021） | AT | MS-01 |
| AC-TEN-006 | FR-TEN-006, NFR-ISO-002 | Given `maxWorkspaces: 50`，When 100 个并发创建，Then 恰好 50 成功、50 返回 `QUOTA_EXCEEDED{field: maxWorkspaces}` | AT | MS-01 |
| AC-TEN-007 | FR-TEN-007 | When 新用户创建，Then 存在 `kind=PERSONAL` Team，邀请成员返回 `PERSONAL_TEAM_IMMUTABLE` | AT | MS-01 |
| AC-TEN-008 | FR-TEN-008 | Given Team `inactivityTimeout: 10m`，平台上限 4h，When 设为 5h，Then 400 `SETTING_EXCEEDS_PLATFORM_LIMIT` | AT | MS-01 |
| AC-TEN-009 | FR-TEN-009, INV-TEN-016 | 持有 `role.manage` 者创建 TEAM 作用域自定义角色（如 `{workspace.read}`）→ 成功并出现在 `ListRoles`；创建含 `team.delete` 或 `user.password.reset` 的角色 → `400 PERMISSION_NOT_DELEGABLE`；创建含操作者不具备权限的角色 → `403 GRANT_EXCEEDS_GRANTOR`；数量超过 `maxCustomRoles`（测试注入）→ `409 CUSTOM_ROLE_LIMIT_EXCEEDED`；修改内置角色 → `409 ROLE_BUILTIN_IMMUTABLE`；删除仍有绑定或被 IdP 映射引用的角色 → `409 ROLE_IN_USE`；从角色中移除一项权限后，持有者在缓存 TTL（测试注入）内相应操作返回 403 且其工作空间访问令牌被撤销 | AT | MS-03 |
| AC-TEN-010 | FR-TEN-010, INV-TEN-003 | When 尝试 UPDATE workspaces.team_id，Then 触发器拒绝 | AT | MS-01 |
| AC-TEN-011 | FR-TEN-011 | When 归档 Team，Then 全部工作空间 STOPPING→STOPPED、新建返回 `TEAM_ARCHIVED`；unarchive 后可新建 | IT | MS-02 |
| AC-TEN-012 | FR-TEN-012 | 所有 TEN 写操作产生审计事件（覆盖率测试：枚举 RPC） | AT | MS-01 |
| AC-TEN-013 | FR-TEN-013, INV-TEN-009/010 | Given `maxTeamDepth: 3`，When 创建第 4 层子 Team，Then `400 TEAM_DEPTH_EXCEEDED`；在个人 Team 下创建子 Team → `403 PERSONAL_TEAM_NO_CHILDREN`；`GetTeamTree(root)` 返回完整子树且每个节点 `path`/`depth` 与 `parentTeamId` 一致 | AT | MS-01（schema）MS-02（API） |
| AC-TEN-014 | FR-TEN-014, INV-TEN-013 | Given alice 为 root `member`、bob 为 root `admin`、子 Team 设置 `memberInheritance: none`，Then alice 在子 Team 无权限、bob 仍可管理子 Team；对（直接基础角色 × 继承基础角色）全组合生成矩阵测试，有效基础角色 = max | AT | MS-02 |
| AC-TEN-015 | FR-TEN-015, INV-TEN-011, UC-022 | 子 Team 配额 > 父有效配额 → `400 QUOTA_EXCEEDS_PARENT_LIMIT`；父 `maxRunningWorkspaces: 20`，两个子 Team 100 个并发启动，Then 子树聚合恰好 ≤ 20 且无死锁（10 轮重复） | AT | MS-02 |
| AC-TEN-016 | FR-TEN-016, INV-TEN-009 | 将 Team 移动到自身后代 → `400 TEAM_CYCLE`；移动后新祖先聚合用量超限 → `409 QUOTA_EXCEEDED`；成功移动后 path/depth 子树全部重算 | AT | MS-03 |
| AC-TEN-017 | FR-TEN-017 | `ListMembers(includeInherited=true)` 返回继承成员并带 `inheritedFromTeamId`；继承角色执行写操作的审计事件含 `details.via` | AT | MS-02 |
| AC-TEN-018 | FR-TEN-018, INV-TEN-012, FS-027 | 归档父 Team → 子树全部 `ARCHIVED(PARENT_ARCHIVED)` 且其工作空间停止；子 Team 单独 unarchive → `409 PARENT_TEAM_NOT_ACTIVE`；删除有子 Team 的 Team → `409 TEAM_HAS_CHILDREN` | IT | MS-02 |
| AC-TEN-019 | FR-TEN-019 | 父 `inactivityTimeout: 1h`，子设 2h → `400 SETTING_EXCEEDS_PARENT_LIMIT`；子未设置时有效值为 1h；子 `boundClusterIds` 不是父的子集 → `400` | AT | MS-02 |
| AC-TEN-020 | FR-TEN-020, NFR-SEC-003 | 静态检查：每个 RPC 的 `(idekube.authz).permission` 都属于权限目录（TEAM 类或 PLATFORM 类），无以角色名注解的 RPC；目录中每个 PLATFORM 类权限至少被一个 RPC 使用；由 proto 注解生成的"权限 → RPC"表与 FR-TEN-020 一致；`GetPermissionMatrix` 返回的目录、可委派标记与内置角色矩阵与 FR-TEN-003/020/022 一致 | AT, RV | MS-01 |
| AC-TEN-021 | FR-TEN-021, INV-TEN-015, INV-TEN-016 | (1) Team admin 为直接成员授予 `workspace-operator` → 成功，其有效权限 = 基础角色 ∪ 附加角色，`GetEffectiveRole` 列出两个授予来源，审计 `role.binding.granted` 含 `scope`、`source`；重复授予幂等；(2) 为非直接成员授予 → `409 MEMBERSHIP_REQUIRED`；把基础角色或 PLATFORM 角色作为附加角色 → `400 ROLE_NOT_ASSIGNABLE` / `ROLE_SCOPE_MISMATCH`；(3) admin 授予含其不具备权限的自定义角色 → `403 GRANT_EXCEEDS_GRANTOR`；(4) 移除成员身份 → 其附加角色绑定被删除，缓存 TTL（测试注入）内权限失效；(5) root 上的附加角色在子 Team 生效，子 Team `memberInheritance: none` 时不生效（root admin 的基础角色仍生效）；(6) `platform-user-admin` 挂起持有 `platform-admin` 的用户 → `403 TARGET_PRIVILEGE_EXCEEDS_ACTOR`，挂起普通用户 → 200；(7) 审计 `details.via` 指向命中所需权限的授予来源 | AT | MS-03 |
| AC-TEN-022 | FR-TEN-022 | 对 3 个预定义职能角色的每个 (角色, 权限) 组合生成测试（含 FR-TEN-022 表中"明确不含"的项）：允许项 2xx、禁止项 403；`workspace-operator` 与 `platform-workspace-operator` 打开 IDE、SSH、删除工作空间均 403；`platform-user-admin` 在任何 Team 的 TEAM 类操作、重置本地密码、修改 `primaryEmail`、授予平台角色均 403 | AT | MS-03 |

## WS

| ID | 需求 | Given / When / Then | 方法 | MS |
|---|---|---|---|---|
| AC-WS-001 | FR-WS-001, UC-005 | Given 有效 GitHub 授权与 READY Cluster，When 以 `https://github.com/o/r/tree/b` 创建，Then 状态序列 PENDING→PROVISIONING→INITIALIZING→RUNNING，仓库在 `/workspace/r` 且分支为 b；相同 Idempotency-Key 重放返回同一 workspaceId | IT | MS-01 |
| AC-WS-002 | FR-WS-002 | Given RUNNING 且 `/workspace/f` 存在，When stop 后 start，Then 文件仍在；`/tmp` 内容丢失 | IT | MS-01 |
| AC-WS-003 | FR-WS-003, UC-007 | Given `inactivityTimeout: 2m`（测试注入值），When 无活动 2 min，Then 自动 STOPPED，condition `AutoStopped/Inactivity`；提前 5 min（测试缩放）收到 IDE 通知；Team 未设置时取平台默认值（测试只断言"取平台配置值"，不断言 2 h 本身） | IT | MS-01 |
| AC-WS-004 | FR-WS-004, UC-016 | When 删除，Then DELETED 且列表默认不显示；保留期（测试 1 min）后 PURGED，PVC 不存在，非 retain 快照删除 | IT | MS-01 |
| AC-WS-005 | FR-WS-005, UC-008 | Given RUNNING，When 创建快照，Then READY 且对象存在、checksum 匹配；从快照创建的新工作空间含原文件 | IT | MS-02 |
| AC-WS-006 | FR-WS-006, UC-020 | Given STOPPED 超过阈值（测试值）且未 pinned，Then ARCHIVED 且 PVC 删除、归档快照 READY；start 后 RESTORING→RUNNING 文件完整 | IT | MS-02 |
| AC-WS-007 | FR-WS-007 | Given Team 允许 `[small]`，When 用 `large` 创建，Then 400 `WORKSPACE_CLASS_NOT_ALLOWED`；DEPRECATED class 不能用于创建 | AT | MS-01 |
| AC-WS-008 | FR-WS-008 | Given 用户级 `FOO=1`、Team 级 `FOO=2`，When 启动，Then 工作空间内 `FOO=2`；secret 变量不在 API 响应与日志中出现 | IT | MS-01 |
| AC-WS-009 | FR-WS-009, UC-009 | Given 应用监听 3000，Then 5 s 内 PortExposure 出现（discovered，visibility=private）；设为 team 后同 Team 用户可访问、非成员 403、未登录 302/401；API 请求非法可见性 → 400 `INVALID_ARGUMENT`；`.idekube.yaml` 声明 `visibility: public` → 端口为 private 且 condition `ConfigWarning` | IT | MS-01（private）MS-02（team） |
| AC-WS-010 | FR-WS-010, NFR-OBS-004 | When 订阅 SSE 并触发 stop，Then 每次 phase 变化 ≤ 2 s 收到事件 | IT | MS-01 |
| AC-WS-011 | FR-WS-011 | Given `.idekube.yaml` 含 tasks/ports，Then 任务执行、端口预声明；非法 YAML → RUNNING + `ConfigWarning` | IT | MS-01 |
| AC-WS-012 | FR-WS-012 | Given STOPPING，When start，Then 409 `WORKSPACE_BUSY`；对 STOPPED 重复 stop 返回 200 无副作用；并发 10 次 start 仅产生 1 个实例 | AT | MS-01 |
| AC-WS-014 | FR-WS-014 | Given pinned，When 超过归档阈值，Then 仍 STOPPED | AT | MS-02 |
| AC-WS-015 | FR-WS-015 | When 以 `ideId: none` 创建，Then RUNNING 且 IDE URL 返回终端页面 [Assumption] | IT | MS-01 |
| AC-WS-016 | FR-WS-016 | Given `maxRunningDuration: 5m`（测试），Then 到期 STOPPED，condition `AutoStopped/MaxDuration` | IT | MS-02 |
| AC-WS-017 | FR-WS-017, FS-005 | Given 阻断 Supervisor→Agent 心跳但 Pod 存活，Then 3 min 后 condition `Unreachable`，且不因无活动停止；恢复后条件清除 | CT | MS-01 |
| AC-WS-018 | FR-WS-018, FS-003 | Given 不存在的镜像，Then FAILED `ImagePullFailed`，Pod 清理；start 重试可再次尝试 | IT | MS-01 |
| AC-WS-019 | FR-WS-019 | 每次 phase 变化产生 `workspace.phase.changed` outbox 事件与审计 | AT | MS-01 |
| AC-WS-020 | FR-WS-020 | When 启动中查看日志，Then 可见 clone 与 task 输出 | MT | MS-01 |
| AC-WS-021 | FR-WS-021, FS-001, FS-034 | Given 某 Shard 的 Agent `UNREACHABLE` 且该 Shard 上有 RUNNING 与 STOPPED 工作空间，When 对 STOPPED 者 start → 409 `AGENT_UNAVAILABLE`；When 对 RUNNING 者 stop：MS-01 → 409 `AGENT_UNAVAILABLE` 且 `desiredState` 未变；MS-02 → 成功、`desiredState=STOPPED`、`phase` 仍 RUNNING 且不活动计时暂停，该 Shard 的 Agent 恢复连接对账后 → STOPPING → STOPPED；同 Cluster 其他 Shard 的工作空间不受影响（多 Shard 部分随 MS-03） | AT, CT | MS-01（拒绝）MS-02（排队） |
| AC-WS-022 | FR-WS-022 | Given 同一 Team，When 创建两个同名工作空间，Then 均成功且 `id` 不同；When 把其中一个改为任意名称（含与他人重名），Then 成功、`generation` 不变、IDE URL/SSH 用户名/路由不变；API 与 CLI 以 `id` 寻址 | AT | MS-01 |

## RT

| ID | 需求 | Given / When / Then | 方法 | MS |
|---|---|---|---|---|
| AC-RT-001 | FR-RT-001 | 一致性测试套件（runtime/spec.md §12）对 K8s Provider 全部通过；proto 中不含 `pod`/`namespace` 等 K8s 专有字段（lint） | AT | MS-01 |
| AC-RT-002 | FR-RT-002 | 在 kind 1.27 与最新版集群上，创建/停止/删除实例，Pod 具备 restricted 安全上下文、PVC 挂载 `/workspace`、`automountServiceAccountToken=false`、`serviceAccountName=idk-workspace`、投射 token 卷的 audience 为平台配置值且 `expirationSeconds=600` | IT | MS-01 |
| AC-RT-003 | FR-RT-003, FR-RT-014, UC-003 | 注册流程端到端（含 `default` Shard 的作用域与 Helm 安装到该 namespace）；重用注册令牌被拒；Cluster `ACTIVE`、Shard 的 Agent `CONNECTED` 后容量可见并标明来源；为同一 Cluster 的第二个 Shard 填写已占用的作用域 → `SCOPE_TAKEN`；Agent 本地 namespace 与作用域不一致 → `ConfigDrift`、拒绝服务 | IT | MS-01 |
| AC-RT-004 | FR-RT-004 | Given 两个 `ACTIVE` Cluster（各自 Shard 的 Agent `CONNECTED`），Team `clusterSelector: {region: eu}`，Then 调度到 eu；只选 Agent `CONNECTED` 的 Shard；STOPPED 工作空间必在所绑定 Shard 启动；该 Cluster cordon 时仍可启动 [Assumption] | AT | MS-02 |
| AC-RT-005 | FR-RT-005, INV-RT-005 | Given 两个 Team 的工作空间在同一集群的**同一 Shard namespace**（0.3.4），When 从 A 向 B 的 Pod IP 发起 TCP，Then 超时/拒绝；同 Team 不同工作空间之间亦拒绝；只有本 Shard 的 Gateway/Agent 可访问 Supervisor 端口 | ST | MS-01 |
| AC-RT-006 | FR-RT-006 | Given 用户镜像为 `ubuntu:24.04`（无 supervisor），Then 工作空间正常 RUNNING | IT | MS-01 |
| AC-RT-007 | FR-RT-007 | Given 私有镜像与 Team 级凭据，Then 拉取成功；无凭据 → `ImagePullFailed` | IT | MS-01 |
| AC-RT-008 | FR-RT-008, FS-006, FS-012 | When kubectl 删除工作空间 Pod，Then ≤ 60 s 工作空间 FAILED `InstanceLost`（仅在按确定性名称直读确认 Pod 不存在后）；When 手工创建带管理标签的孤儿 Pod，Then 宽限期（测试注入）后被删除并审计；When 手工创建带管理标签的孤儿 PVC，Then runtime 不删除它，并产生 `runtime.orphan.detected{kind=volume}`（后续处置见 AC-STO-008） | CT | MS-01 |
| AC-RT-009 | FR-RT-009 | drain 后所有 RUNNING 停止且用户收到通知；decommission 存在 READY 卷时拒绝 | IT | MS-02 |
| AC-RT-011 | FR-RT-011 | Docker Provider 通过一致性测试；`idekube-platform all-in-one` + Docker 完成 UC-005 | IT | MS-02 |
| AC-RT-012 | FR-RT-012, NFR-AVL-003, FS-001 | 断开某 Shard 活跃 Agent 到控制面的网络 5 min（备用关闭或同样被隔离）：该 Shard 的 RUNNING 工作空间 IDE（direct）可用、Agent 继续中继 Supervisor；该 Shard Agent 连通性 `UNREACHABLE`、工作空间 condition `AgentUnreachable`、Cluster 健康派生为 `DEGRADED`（单 Shard 时 `UNREACHABLE`）；恢复后 ≤ 30 s `CONNECTED` 且无状态漂移 | CT | MS-01 |
| AC-RT-013 | FR-RT-006, NFR-SEC-010, INV-RT-008, ADR-0016, FS-031 | Given RUNNING 工作空间，Then：(1) Supervisor 以投射 token 完成 Register 后才收到机密；(2) 用 Pod 内的投射 token 访问 kube-apiserver → 401，`idk-workspace` 不存在任何 RoleBinding/ClusterRoleBinding；(3) 用实例 A 的 token 以实例 B 的 instanceId Register → 拒绝并审计 `runtime.supervisor.register_denied`；(4) token 轮换（测试中缩短有效期或等待轮换）后 Supervisor 重连成功；(5) Pod 删除后用其旧 token Register → 拒绝；(6) 快照辅助 Pod 未通过校验时收不到预签名 URL；(7) kube-apiserver 不可用期间新实例 Register 失败、已运行实例不受影响，恢复后自动完成；(8) 位于其他 Shard namespace、或所有权标签与请求不符的 Pod 出示的 token → 拒绝（0.3.4，ADR-0018 §7） | ST, CT | MS-01 |
| AC-RT-014 | FR-RT-013, NFR-AVL-008, INV-RT-009, FS-002, FS-035, FS-039 | Given 一个 Shard 开启备用、N 个 RUNNING 工作空间，When kill 活跃 Agent Pod，Then 备用在本地 Lease 时长内成为 leader，并在测试注入的时限内完成 Shard 租约获取与 Resync，epoch 加 1，无工作空间被停止或进入 FAILED；When 只阻断活跃 Agent 到控制面的网络（集群内可达），Then 备用不上位、该 Shard 连通性 `UNREACHABLE`、计时器暂停，且任一时刻 `idekube_agent_role{role=active}` 之和 ≤ 1；When 关闭备用，Then 只运行一个 Agent，`standbyPresent=false` 可见；When 滚动重启全部 controller 副本，Then Agent 切换次数为 0；When 两个 Agent 用同一注册令牌并发冷启动，Then 恰一次兑换成功、最终一主一备，选主前无变更型 K8s 调用 | CT | MS-02 |
| AC-RT-015 | FR-RT-014, FR-RT-008, INV-RT-010, FS-041 | Given 同一 Cluster 两个 Shard（MS-01 以 fake Provider 模拟），When 把 Shard B 某 Pod 的 `shard-id` 改为 A、删除某 PVC 的 `shard-id`、手工创建缺少 `shard-id` 的托管 Pod，Then 无任何对象被删除，B 的工作空间不进入 `FAILED(InstanceLost)`，出现 `OwnershipConflict` 或 `UNLABELED` 登记并告警；When 单轮待删孤儿实例超过按 Shard 的批量阈值（测试注入），Then 本轮不删并告警；Provider 删除调用均带 Preconditions，K8s 审计日志中无集合删除 | AT, CT | MS-01（fake Provider、单 Shard 下的标签与前置条件）MS-03（真实多 Shard） |
| AC-RT-016 | FR-RT-005, NFR-ISO-003, INV-RT-005, INV-RT-011, FS-043 | Given Team A 与 Team B 的工作空间在同一 Shard namespace，Then `CreateInstance(team A, B 的卷)` 被拒；引用 B 的 `idk-pull-*` 被拒；透传标签中的 `idekube.io/` 前缀被剥离；网络隔离同 AC-RT-005；安装自检在"存在 Agent 以外可 get secrets / create pods / exec 的主体"时失败并给出提示 | ST | MS-01 |
| AC-RT-017 | FR-WS-021, NFR-AVL-003, SMR-02, SMR-08, FS-034 | Given 同一 Cluster 两个 Shard，When 断开 Shard A 的 Agent，Then A 的工作空间 condition `AgentUnreachable`、`start` → `AGENT_UNAVAILABLE`，Shard B 的工作空间照常启停，Scheduler 不再绑定 A，Cluster 健康为 `DEGRADED` 且 conditions 指明 A；When A 反复断连（测试注入周期），Then 过渡态截止时间按累计时长顺延，超过上限（测试注入）后 `FAILED(ShardUnreachableTimeout)`；A 上尚未建卷的 `PENDING` 被重新调度到 B（T23）；只暂停 A 的孤儿卷 GC | CT | MS-01（单 Shard 语义）MS-03（多 Shard） |
| AC-RT-018 | FR-RT-015, FR-WS-023, SMR-09, UC-026, FS-044 | Given Shard B 上有 RUNNING、STOPPED 与 pinned 工作空间，When drain B，Then 用户收到通知、RUNNING 停止、STOPPED 被排空归档、pinned 在通知期（测试注入）后归档，B 回到 `CORDONED`；decommission 守卫：有绑定 → `SHARD_IN_USE`，有未登记孤儿 → `SHARD_HAS_ORPHANS`，最后一个 Shard → `LAST_SHARD`；When 删除 B 的 namespace 后 force-decommission，Then 未确认 → `DATA_LOSS_NOT_CONFIRMED`，确认后 B 的工作空间转为 `ARCHIVED`（有归档）或 `FAILED(ShardLost)`，同 Cluster 其他 Shard 不受影响 | AT, CT | MS-03 |
| AC-RT-019 | INV-RT-009, INV-IAM-006, NFR-SEC-011, FS-036, FS-037, FS-042 | Given 当前 epoch = e，When 以 e−1 下发命令（模拟停顿后的旧 controller），Then Agent 拒收（`STALE_EPOCH`）且不发起任何 K8s 调用；When Agent 以低 epoch 上报事件，Then 控制面丢弃；When 用 Shard A 的 Agent 凭据上报 Shard B 的实例、或为 B 的实例请求 InstanceSpec，Then `PERMISSION_DENIED/SHARD_MISMATCH` 并审计；When 删除 Pod 后以同名重建并以新 incarnation Register，Then 拒绝；`kubectl auth can-i --list` 对 Agent ServiceAccount 的结果与安装文档的权限清单一致，且不含 namespaces 权限 | ST, CT | MS-01 |

## NET

| ID | 需求 | Given / When / Then | 方法 | MS |
|---|---|---|---|---|
| AC-NET-001 | FR-NET-001 | `https://<ws>.ws.test/` 返回 IDE；`https://3000-<ws>.ws.test/` 返回应用；WebSocket 与 SSE 透传正常（IDE 终端可交互） | IT | MS-01 |
| AC-NET-002 | FR-NET-002 | path 模式下 `/ws/<id>/` 返回 IDE，cookie `Path` 限定 | IT | MS-02 |
| AC-NET-003 | FR-NET-003, NFR-SEC-003 | 无 cookie 浏览器 → 302 控制台；他人会话 → 403；cookie `Domain` 等于工作空间 host，不含父域；控制台 cookie 不发送到工作空间域 | ST | MS-01 |
| AC-NET-004 | FR-NET-004, C-016, INV-WS-013 | Given RUNNING 工作空间（IDE、一个 private 端口、一个 team 端口），When 对 IDE、每个端口、`/_idk/status`、`/_idk/tunnel` 与 SSH 发起无凭据访问，Then 浏览器 302 到控制台、非浏览器 401、SSH 拒绝，且 Gateway 未向实例发起任何上游连接；`INITIALIZING` 时无凭据访问同样 302/401；Team 设置与平台策略中不存在可开启匿名访问的配置项（schema 检查） | ST, IT | MS-01 |
| AC-NET-005 | FR-NET-005, UC-010 | `ssh -p 2222 <ws>@gw` 以已注册公钥登录成功；`scp` 与 VS Code Remote-SSH 可用；STOPPED 工作空间返回 banner | IT | MS-01 |
| AC-NET-006 | FR-NET-006 | `idekube port-forward <ws> 15432:5432` 后本地可连接工作空间内 Postgres | IT | MS-02 |
| AC-NET-007 | FR-NET-007 | terminate 模式证书正确；passthrough 模式信任代理头且非信任源头被剥离 | IT | MS-01 |
| AC-NET-008 | FR-NET-008, FS-025 | tunnel 模式 Cluster 的工作空间可访问；断开 tunnel → 503 `CLUSTER_TUNNEL_DOWN`，恢复后自愈 | CT | MS-02 |
| AC-NET-009 | FR-NET-009 | 超过 `maxConnsPerWorkspace` 的连接被 429/断开 | PT | MS-02 |
| AC-NET-010 | FR-NET-010, NFR-AVL-002, FS-013 | 停止 server 15 min：已有 cookie 用户 IDE 持续可用；新用户获 503 页面；恢复后正常 | CT | MS-01 |
| AC-NET-011 | FR-NET-011, INV-WS-014, INV-IAM-006, ADR-0011 | Given 一个 Cluster 两个 Shard（不同 `workspaceDomain`）、各一个 Gateway，When 创建工作空间，Then 绑定一个 ACTIVE Shard、`ideUrl`/`sshEndpoint` 使用该 Shard 配置，stop/start 后 Shard 与 URL 不变；用 Shard A 的 Gateway 凭据请求 Shard B 的路由 → 拒绝；停止 Shard A 的 Gateway，Shard B 的工作空间访问不受影响；cordon Shard A 后新工作空间只绑定 B；decommission 仍有绑定工作空间的 Shard → 409 `SHARD_IN_USE`；Shard 数超过上限（测试注入）→ `SHARD_LIMIT_EXCEEDED`；单 Cluster 时 `default` Shard 自动创建；用 Shard A 的 Agent 凭据向 Shard B 的 Gateway 建隧道 → 拒绝，换主后 Gateway 只保留 epoch 最高的隧道（0.3.4） | IT | MS-01（default Shard 子集）MS-03（多 Shard，0.3.4 由 MS-02 调整，OQ-045） |
| AC-NET-012 | FR-NET-012 | 每个 HTTP 请求、WebSocket 连接、SSH 会话与 CLI 隧道各产生一条 JSON 访问日志，字段名与平台 slog 日志一致；请求携带 `Authorization`、Cookie、含 JWT 形态值的 path 与 query 时，日志中不出现这些值；阻塞输出或打满队列后请求时延不受影响且 `idekube_gateway_access_log_dropped_total` 增加；`sampleRatio`（测试注入）生效且 5xx 与拒绝不被采样丢弃；若采用 zerolog，一致性测试证明两种编码对同一记录输出等价 JSON，并附基准结果 | AT, PT | MS-01 |

## STO

| ID | 需求 | Given / When / Then | 方法 | MS |
|---|---|---|---|---|
| AC-STO-001 | FR-STO-001, INV-STO-001 | 每工作空间恰一个 READY 卷；删除 PURGED 后 PVC 不存在 | IT | MS-01 |
| AC-STO-002 | FR-STO-002 | 快照对象键符合 `snapshots/<team>/<ws>/<id>.tar.zst`；1 GiB 目录快照 ≤ 2 min [Assumption] | PT | MS-02 |
| AC-STO-003 | FR-STO-003 | 归档后在另一个 Cluster 恢复（两个 kind 集群共享 MinIO）文件完整 | IT | MS-02 |
| AC-STO-004 | FR-STO-004 | mock SnapshotStore 插件可替代 S3 完成快照/恢复 | AT | MS-02 |
| AC-STO-005 | FR-STO-005, INV-STO-003 | 过期快照被 GC；Store 中孤儿对象超过宽限期（测试注入）被删；`retain` 快照不删；快照 ID 晚于 DB 快照高水位的孤儿对象不被删除且告警 | AT | MS-02 |
| AC-STO-006 | FR-STO-006 | Team 用量 API 返回卷与快照总量，误差 ≤ 5% | AT | MS-02 |
| AC-STO-007 | FR-STO-007, NFR-AVL-006, FS-010 | 归档上传中途失败：PVC 仍存在、工作空间 STOPPED、condition `ArchiveFailed`；重试成功后才删卷 | CT | MS-02 |
| AC-STO-008 | FR-STO-008, INV-STO-005, FS-012 | 表驱动分类测试覆盖 `KNOWN_DELETED` / `UNKNOWN_OLD` / `UNKNOWN_NEW` / `CONFLICT` / 非孤儿；宽限期（测试注入）内不删除；宽限期满且复核通过 → 删除并审计（含分类）；复核时卷已被挂载或出现 DB 记录 → 不删除（`RESOLVED`）；`UNKNOWN_NEW`/`CONFLICT` 从不自动删除，仅 `delete-now` 显式确认可删；超批量阈值 → 该 Shard 挂起删除并告警；该 Shard 的 Agent 失联时不推进 `RESOLVED` 与删除；暂停 GC 后不删除；`snapshotBeforeDelete=true` 时保存失败则不删除；CT：将 DB 恢复到旧备份后运行 GC，无任何卷被自动删除 | AT, CT | MS-01（不含删除前保存）MS-02（删除前保存） |

## SCM

| ID | 需求 | Given / When / Then | 方法 | MS |
|---|---|---|---|---|
| AC-SCM-001 | FR-SCM-001 | github/gitlab/generic-git 三种连接各完成一次私有仓库克隆 | IT | MS-01 |
| AC-SCM-002 | FR-SCM-002 | 工作空间内 `git fetch` 成功；`git config` 与磁盘不含明文 token；授权撤销后新启动 FAILED `RepositoryAccessDenied` | ST | MS-01 |
| AC-SCM-003 | FR-SCM-003 | 从 Project 创建的工作空间继承 class/IDE 覆盖 | AT | MS-01 |
| AC-SCM-004 | FR-SCM-004 | 解析表（scm/spec.md §5）每行一个测试用例 | AT | MS-01 |
| AC-SCM-005 | FR-SCM-005 | push 事件经 webhook 产生 `scm.push` | IT | MS-02 |
| AC-SCM-006 | FR-SCM-006 | Deploy Key 克隆 SSH 仓库成功 | IT | MS-02 |

## OBS

| ID | 需求 | Given / When / Then | 方法 | MS |
|---|---|---|---|---|
| AC-OBS-001 | FR-OBS-001, NFR-OBS-003, INV-OBS-001 | 枚举所有写 RPC 并各调用一次，Then `audit_events` 覆盖率 100%；在 outbox 插入处注入失败 → 请求失败且无业务写入（fail-closed）；杀掉 Dispatcher 再恢复，Sink 收到全部事件无丢失（可重复，按 `id` 去重） | AT/CT | MS-01 |
| AC-OBS-002 | FR-OBS-002 | 每个进程 `/metrics` 含该子系统 spec 列出的指标名 | AT | MS-01 |
| AC-OBS-003 | FR-OBS-003, NFR-SEC-008 | 日志为 JSON 且含 `request_id`；注入含 `password=` 的输入后日志中为 `[REDACTED]` | AT | MS-01 |
| AC-OBS-004 | FR-OBS-004 | 一次创建工作空间的 trace 覆盖 server→controller→agent→supervisor 四个 span 来源 | IT | MS-02 |
| AC-OBS-005 | FR-OBS-005 | 运行 10 min 后 usage 显示 ≈600 s（误差 ≤ 5%）；控制器重启不产生重复记录 | AT | MS-02 |
| AC-OBS-006 | FR-OBS-006, UC-012 | Team auditor 查询仅返回本 Team；导出 JSONL；跨 Team 403 | AT | MS-02 |
| AC-OBS-007 | FR-OBS-007 | DB 断开时 `/readyz` 503、`/healthz` 200 | AT | MS-01 |
| AC-OBS-008 | FR-OBS-008 | 自动停止前 IDE 收到通知；webhook 渠道收到 `workspace.failed` | IT | MS-01/02 |
| AC-OBS-009 | FR-OBS-009, INV-OBS-005, FS-030, ADR-0014 | (1) server/controller/gateway 每个进程的本地审计文件包含其产生的事件（`id` 与 L1 一致）、文件权限 0600；(2) Gateway 本地审计目录只读或写满 → 新访问 503 `AUDIT_UNAVAILABLE`、已建立的 WebSocket 不中断；(3) 停止 server 15 min 期间的 Gateway 访问，恢复后全部出现在 `audit_events` 且按 `id` 无重复；(4) 未补传文件不被轮转清理；(5) server 本地审计文件连续写失败达阈值（测试注入）→ `/readyz` 503 | AT, CT | MS-01 |

## PLG

| ID | 需求 | Given / When / Then | 方法 | MS |
|---|---|---|---|---|
| AC-PLG-001 | FR-PLG-001 | 注册表列出 ≥ 9 个扩展点且每个有 proto 定义 | RV | MS-01 |
| AC-PLG-002 | FR-PLG-002, INV-PLG-001 | depguard 检查通过；核心二进制不链接 `k8s.io/client-go`（`go version -m` 验证 `idekube-platform` 二进制） | AT | MS-01 |
| AC-PLG-003 | FR-PLG-003, UC-017 | 外部 mock IdP 插件通过 Unix socket 握手并完成登录 | IT | MS-02 |
| AC-PLG-004 | FR-PLG-004 | 配置缺少必填项 → 启动失败并输出 `plugins[i].config.<path>` | AT | MS-01 |
| AC-PLG-005 | FR-PLG-005, FS-019 | kill 外部插件进程：对应 IdP UNHEALTHY、其他 IdP 可登录；自动重启后恢复 | CT | MS-02 |
| AC-PLG-006 | FR-PLG-006 | `idekube plugin init` 生成的骨架能通过 conformance 的"空实现"子集 | AT | MS-02 |
| AC-PLG-007 | FR-PLG-002, INV-PLG-002, ADR-0015 | Given 一个阻塞不返回的内置 fake 插件，When 经 `Point` 获取并调用，Then 在扩展点超时（测试注入）内返回 `DEADLINE_EXCEEDED`，计入 `idekube_plugin_calls_total` 与熔断（连续失败后打开）；同名重复 `Register` 与 `Build` 之后 `Register` 均返回 error；配置启用未注册的 builtin → 启动失败 `PLUGIN_NOT_REGISTERED`；CI 中 golangci-lint（`gochecknoinits`、禁止对 `plugins/**` 空白导入）与 depguard 通过 | AT | MS-01 |

## ADM

| ID | 需求 | Given / When / Then | 方法 | MS |
|---|---|---|---|---|
| AC-ADM-001 | FR-ADM-001, NFR-OPS-002 | `idekube-platform config validate` 对错误配置输出路径；env 覆盖文件；`${env:X}` 解析 | AT | MS-01 |
| AC-ADM-002 | FR-ADM-002 | 删除被引用的 class → 409；deprecate 后不可新建但已有可启动 | AT | MS-01 |
| AC-ADM-003 | FR-ADM-003 | `maintenanceMode: true` 时创建/启动返回 `MAINTENANCE_MODE`，stop 正常 | AT | MS-01 |
| AC-ADM-004 | FR-ADM-004 | 控制台完成 UC-002/004/005/006/009 的手动验收脚本 | MT | MS-01 |
| AC-ADM-005 | FR-ADM-005 | CLI `login/ws create/start/stop/ssh/logs` 可用且 `--json` 输出合法 | AT | MS-01 |
| AC-ADM-006 | FR-ADM-006, INV-TEN-017 | 挂起行为见 AC-IAM-008；platform-admin 调用 `UpdateUser` 修改显示名成功并产生审计 `user.updated`；把 `primaryEmail` 改为该用户已关联且已验证 Identity 的邮箱成功，改为其他邮箱 → `400 IAM_PRIMARY_EMAIL_NOT_LINKED`；`UserAdminService` 中不存在授予平台角色的 RPC（接口静态检查）；挂起或注销最后一个 `ACTIVE` platform-admin → `409 LAST_PLATFORM_ADMIN`；委派给 `platform-user-admin` 的行为见 AC-TEN-021/022 | AT | MS-01 |
| AC-ADM-007 | FR-ADM-007, NFR-OPS-003 | 从 v0.1 数据库升级到 v0.2 迁移成功且可回滚一版 | IT | MS-02 |

## NFR

| ID | 需求 | Given / When / Then | 方法 | MS |
|---|---|---|---|---|
| AC-NFR-SCA-001 | NFR-SCA-001 | 2 → 4 server 副本，创建/查询混合负载吞吐 ≥ 1.8x | PT | MS-02 |
| AC-NFR-SCA-002 | NFR-SCA-002 | 模拟 Agent（无真实 Pod）达到 5,000 RUNNING、20 Cluster，控制面 CPU/内存线性，reconcile 延迟 P95 ≤ 5 s | PT | MS-03 |
| AC-NFR-SCA-006 | NFR-SCA-006, A-013 | 单 Shard 内以 `maxInstancesPerShard`（测试注入）个实例与持续状态变化压测：测得事件上报延迟 P95 与切换/重连后 Resync 时长，与用户确认阈值；达到上限的 Shard 不再被 Scheduler 绑定并告警；对比同等对象数下单 Shard 与多 Shard 的事件延迟（验证 A-013） | PT | MS-03 |
| AC-NFR-AVL-004 | NFR-AVL-004, UC-018 | 滚动升级期间持续创建/停止，无请求失败超过 1%，进行中转换完成 | CT | MS-02 |
| AC-NFR-AVL-005 | NFR-AVL-005, FS-008 | 在 PROVISIONING 中 kill controller，新实例接管后工作空间最终 RUNNING 且仅一个 Pod | CT | MS-01 |
| AC-NFR-AVL-008 | NFR-AVL-008 | 主备切换见 AC-RT-014；另测 tunnel 模式切换期间 IDE 会话中断时长与切换宽限窗口内无 `Unreachable` 误判 | CT | MS-02 |
| AC-NFR-AVL-007 | NFR-AVL-007, INV-WS-008 | 任一过渡态注入阻塞，到 deadline 后转 FAILED/回退且无残留资源 | CT | MS-01 |
| AC-NFR-SEC-002 | NFR-SEC-002, INV-IAM-004 | `pg_dump` 全文搜索无明文 token/密码；KEK 轮换后旧数据可读 | ST | MS-01 |
| AC-NFR-SEC-004 | NFR-SEC-004 | 工作空间内 `docker`/特权操作失败；无法访问控制面 DB 端口；可访问互联网 | ST | MS-01 |
| AC-NFR-SEC-007 | NFR-SEC-007 | 每 IP 登录 > 10 次/min 被 429 | ST | MS-02 |
| AC-NFR-SEC-009 | NFR-SEC-009 | 控制台 API 的跨站 POST 被拒；HSTS/CSP 头存在 | ST | MS-01 |
| AC-NFR-SEC-010 | NFR-SEC-010, INV-RT-007, INV-IAM-004 | Given 运行中的工作空间（含 secret 环境变量、SCM 授权）与一次进行中的快照，When 导出其命名空间全部对象（Pod spec、ConfigMap、Secret）、etcd 备份、工作空间卷与辅助 Pod 的环境变量，Then 检索不到任何 secret 值、git token、实例/工作空间 token 或预签名 URL（kubelet 管理的投射 token 卷不属于工作空间机密，NFR-SEC-010 (5)，且不出现在 etcd 中）；平台在 Shard namespace 中创建的 Secret 只有 `idk-pull-*`（`ownerReferences` 指向 Pod、Pod 删除后消失）与 Agent 自身凭据 `idk-agent-credential`（Agent 与工作空间同处时，OQ-046；仅 Agent ServiceAccount 可读）；`idempotency_keys` 中不含 PAT 等明文；工作空间进程环境中可见 secret 值（预期行为） | ST | MS-01 |
| AC-NFR-SEC-011 | NFR-SEC-011 | 见 AC-RT-019 末项；Agent 在 Shard namespace 之外的 namespaced 访问被拒；集群级权限只有清单所列项 | ST | MS-01 |
| AC-NFR-PERF-001 | NFR-PERF-001 | 冷创建 50 次：P50 ≤ 60 s，P95 ≤ 180 s（镜像已缓存） | PT | MS-02 |
| AC-NFR-PERF-002 | NFR-PERF-002 | 热启动 50 次：P50 ≤ 10 s，P95 ≤ 30 s | PT | MS-01 |
| AC-NFR-PERF-003 | NFR-PERF-003 | 读 API P95 ≤ 200 ms @ 500 rps | PT | MS-02 |
| AC-NFR-PERF-004 | NFR-PERF-004 | Gateway 额外延迟 P95 ≤ 10 ms（direct） | PT | MS-02 |
| AC-NFR-OPS-001 | NFR-OPS-001 | 干净机器 `make dev-up`（kind）≤ 10 min 完成 UC-005 | MT | MS-02 |
| AC-NFR-OPS-006 | NFR-OPS-006 | 随机杀 controller 100 次（每次处于不同 phase），无人工干预下全部工作空间到达 desiredState | CT | MS-02 |
| AC-NFR-PORT-001 | NFR-PORT-001 | `go list -deps` 不含 aws/gcp/azure SDK（S3 插件除外且位于 plugins/） | AT | MS-01 |
| AC-NFR-PORT-002 | NFR-PORT-002 | 断网环境按离线清单安装并完成 UC-005 | MT | MS-03 |
| AC-NFR-ISO-001 | NFR-ISO-001, INV-TEN-008 | 静态检查：所有租户表访问经 Repository；跨 Team ID 猜测攻击测试 100% 403/404 | ST | MS-01 |
| AC-NFR-ISO-003 | NFR-ISO-003, INV-RT-004 | `shared`：见 AC-RT-005/016；`dedicated-nodes`：工作空间只落在 Team 专属节点池；`dedicated-cluster`：Team 只调度到绑定的 Cluster；隔离要求高于所选 Shard 能力时拒绝调度 | IT, ST | MS-02 |

## 不变量验收（AC-INV-*）

| ID | 不变量 | 验证 | MS |
|---|---|---|---|
| AC-INV-TEN-001 | INV-TEN-001/002/005/006/007 | 单测 + 并发测试 + invariant-checker 巡检 0 违反 | MS-01 |
| AC-INV-TEN-002 | INV-TEN-009/010/011/012/013 | 树不变量：随机生成树 + 随机移动/归档/删除操作序列（property test），每步后 path 重算一致、无环、深度有界、祖先状态单调、有效基础角色单调；invariant-checker 巡检 0 违反 | MS-02 |
| AC-INV-TEN-003 | INV-TEN-014 | 映射同步属性测试：随机生成 MANUAL / 多 IdP 映射组合与随机组变化序列，每步后检查映射行只由其 IdP 维护、无 owner、MANUAL 行未变；API 写映射行被拒 | MS-02 |
| AC-INV-TEN-004 | INV-TEN-013/015/016/017 | 授权属性测试：随机生成 Team 树、成员身份、附加/平台角色绑定、自定义角色与阻断设置，(a) 每个 Team 的有效权限满足 INV-TEN-013(b) 的继承单调；(b) 随机授予/撤销/定义操作序列中，所有成功的操作都满足授予上界，且任何非 platform-admin 用户经授予获得的权限都不超过授予者当时的权限；(c) 附加角色绑定始终有对应的直接 Membership；(d) 随机并发撤销/挂起后 `ACTIVE` platform-admin ≥ 1；invariant-checker 巡检 0 违反 | MS-01（基础角色与平台角色部分）/ MS-03（全部） |
| AC-INV-IAM-001 | INV-IAM-001~006 | 单测 + ST | MS-01 |
| AC-INV-WS-001 | INV-WS-001~014 | 状态机表驱动测试覆盖全部转换（含所绑定 Shard 的 Agent `UNREACHABLE` 下排队的 stop、T23 解绑重调度、T24 强制退役）；INV-WS-014 双向一致由 invariant-checker 巡检；INV-WS-013 由 AC-NET-004 的无凭据探测覆盖；INV-WS-014 由 Shard 绑定巡检覆盖；invariant-checker 在 24 h 混沌运行后 0 违反 | MS-01（核心）MS-02（归档相关、多 Shard） |
| AC-INV-RT-001 | INV-RT-001~006 | 对账测试 + 架构检查 | MS-01 |
| AC-INV-RT-002 | INV-RT-009~011 | 属性测试：随机交错 Agent 崩溃、本地 Lease 丢失、controller 停顿、Agent↔控制面分区，每步断言同一 Shard 至多一个服务者、低 epoch 命令不被执行；加上 AC-RT-015/016/019 | MS-01（epoch、所有权、跨 Team 引用）MS-02（本地选主） |
| AC-INV-STO-001 | INV-STO-001~005 | 单测 + GC 测试；INV-STO-005 见 AC-STO-008 | MS-01（INV-STO-001/005）MS-02（其余） |
| AC-INV-OBS-001 | INV-OBS-001~005 | 覆盖率测试 + DB 权限测试（UPDATE audit_events 被拒）+ 本地审计文件故障注入（INV-OBS-005，见 AC-OBS-009） | MS-01 |
| AC-INV-PLG-001 | INV-PLG-001~003 | CI depguard + 启动校验测试 + AC-PLG-007（内置插件同样受包装） | MS-01 |
