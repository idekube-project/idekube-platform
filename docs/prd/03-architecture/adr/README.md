# 架构决策记录（ADR）索引

| 项目 | 值 |
|---|---|
| 标题 | ADR 索引 |
| 状态 | Draft |
| 版本 | 0.4.0 |
| 最后更新 | 2026-10-19 |
| 上游依赖 | [../architecture.md](../architecture.md) |

## 规则

- ADR 只追加，不删除；被替代时在原 ADR 顶部标注 `Superseded by ADR-xxxx`。
- 每个 ADR 包含：状态、背景、决策驱动因素、备选方案与权衡、决策、后果、关联需求。
- 状态 ∈ `proposed` / `accepted` / `deprecated` / `superseded`。
- **待重审**（0.3.6，用户 2026-10-15 裁决）：Gateway 整体重审与 Supervisor 身份复核继续推迟、不设最晚决策点。标注"待重审"的 ADR（ADR-0005、ADR-0011、ADR-0016，以及 ADR-0018 §11/§14 的条款）不在 MS-00"ADR 评审通过（proposed → accepted）"的门禁之内；MS-01 按其当前基线实现，重审后可能返工（milestones 风险栏）。
- 0.3.7：ADR-0003/0006/0011/0015/0016/0017/0018/0019/0020 追加补充或勘误（只追加，正文不改写）；ADR-0003 的 `dedicated-nodes` 按用户裁决删除。
- 0.3.9：ADR-0004/0006/0014/0017/0018/0020/0021 追加补充（只追加；ADR-0021 中"三层互相独立"的过度表述按用户裁决以删除线保留并由补充更正）。
- 0.4.0：ADR-0004/0006/0008/0017/0018/0020/0021 追加补充（只追加；ADR-0017 补充以"每个 RPC 恰好一个授权声明"取代 0.3.9 补充中只有权限一种形式的表述，并以两步转移取代 0.3.9 补充第 4 条的双资源写法）。
- 0.3.8：新增 ADR-0021；ADR-0003/0006/0017/0018/0020 追加补充，ADR-0010 状态行标注被取代的语句；ADR-0003 的分级运行时隔离（含 `dedicated-cluster`）按用户裁决整体删除。

## 索引

| ID | 标题 | 状态 | 关联需求 |
|---|---|---|---|
| [ADR-0001](ADR-0001-runtime-provider-abstraction-and-agent-model.md) | 插件化 RuntimeProvider 抽象与 Agent 出站连接模式；0.3.4 补充指向 ADR-0018 | proposed（决策 4 与决策 5 的 per-team namespace superseded by ADR-0018） | FR-RT-001/003/012, C-004, C-006, G-004 |
| [ADR-0002](ADR-0002-identity-provider-abstraction.md) | 身份源抽象：内置 Identity Broker + IdP 插件接口 | proposed（SCIM 一句 superseded by ADR-0013） | FR-IAM-001/002/003, G-002 |
| [ADR-0003](ADR-0003-multi-tenancy-isolation-model.md) | 多租户隔离模型：Team 为租户单元、共享库 team_id 作用域、分级运行时隔离；0.3.4 补充 Shard namespace 标签隔离 | proposed（§租户层级与决策 5 superseded by ADR-0010；决策 3 的 per-team namespace superseded by ADR-0018）；0.3.7 补充：删除 `dedicated-nodes`；0.3.8 补充：决策 3 的分级运行时隔离（含 `dedicated-cluster`）整体删除，Cluster–Team 绑定只作调度范围 | FR-TEN-*, NFR-ISO-*, C-010 |
| [ADR-0004](ADR-0004-stateless-control-plane-and-state-store.md) | 控制面无状态化与状态存储：PostgreSQL 真相源 + 事务 outbox；0.3.0 补充指向 ADR-0014 | proposed；0.3.9 补充：单一 outbox 表归 db、扇出消费者用提交水位游标；0.4.0 补充：消费者三类与登记表、撤销同步写入并基于提交水位读取、数据库会话超时、批量管理操作每个工作空间一个短事务（"一个 RPC 一个事务"的明文例外） | NFR-SCA-001, NFR-AVL-005, C-005, G-001 |
| [ADR-0005](ADR-0005-workspace-network-access.md) | 工作空间网络接入：统一 Gateway、子域名路由、per-workspace 凭据、direct/tunnel 双模 | proposed（决策 2 的 public 一句 superseded by ADR-0012；决策 3 的 G3/按 Cluster 配置 superseded by ADR-0011）；**待重审**（OQ-054） | FR-NET-*, C-007, G-007 |
| [ADR-0006](ADR-0006-workspace-reconciliation-model.md) | 工作空间协调模型：期望/观察分离 + 连接亲和分片 Controller；0.3.4 补充租约单元改为 Shard | proposed（决策 2 的 `cluster_leases` superseded by ADR-0018）；0.3.6 补充：超时扫描执行者、期望状态单一入口、写回 fencing；0.3.7 补充：管理操作只写期望状态、`desiredState = ARCHIVED`、决策 2 勘误；0.3.8 补充：失败回退后只在 `generation > observedGeneration` 时重入、决策 5 勘误；0.3.9 补充：归档意图的来源、取消与重新归档为独立命令、工作空间设置只在停止时写入；0.4.0 补充：系统路径改经 `CancelArchive`、管理员的不可取消归档与停止后归档、T27、提前清除、内容初始化标记、写回先锁工作空间行 | FR-WS-012, FR-WS-018, FR-RT-008, NFR-OPS-006 |
| [ADR-0007](ADR-0007-plugin-mechanism.md) | 插件机制：内置注册 + 外部 gRPC 进程，不使用 Go plugin / WASM；0.3.0 补充 identity 插件第二宿主；0.3.1 补充指向 ADR-0015；0.3.6 补充宿主分配 | proposed | FR-PLG-*, G-006 |
| [ADR-0008](ADR-0008-api-style.md) | API 风格：protobuf + Connect 协议，REST/JSON 与 gRPC 同源 | proposed；0.3.6 补充：首个发布之前直接删除被取代的契约；0.4.0 补充：按作用域拆分的 RPC 命名 `<Verb><My\|Team\|Platform><Noun>` | FR-ADM-004/005, FR-WS-010 |
| [ADR-0009](ADR-0009-authorization-model.md) | 授权模型：内置 RBAC（角色 → 权限字符串），预留 AuthorizationHook；0.2.0 追加 §角色继承；0.3.0 补充 OQ-026 确认与 `workspace.update`；0.3.3 补充指向 ADR-0017 | proposed（决策 4、决策 5 与补充 0.2.0 的 max 判定 superseded by ADR-0017） | FR-TEN-003/004/009/014, NFR-SEC-003 |
| [ADR-0010](ADR-0010-team-hierarchy.md) | Team 嵌套模型：Team 树（自引用）而非独立 Organization 实体；角色/配额/设置继承与级联规则 | proposed（§2 有效角色 max 作为授权依据的部分 superseded by ADR-0017；0.3.8：隔离级别继承的语句由 ADR-0003 补充 0.3.8 取代）；0.3.6 补充：SSH 用户名只用 `{wsId}` | FR-TEN-013~019, INV-TEN-009~013, OQ-003/025/026/027（decided） |
| [ADR-0011](ADR-0011-gateway-shards.md) | Gateway 分 Shard 部署：每个 Cluster 可有多个 Shard，每个 Shard 一个 Gateway；0.3.4 补充 Shard 为统一分区单元 | proposed（决策 1 由 ADR-0018 扩展；决策 2 的里程碑与决策 7 superseded by ADR-0018；决策 3 待 Gateway 重审，OQ-047）；**待重审**（OQ-047、OQ-054）；0.3.7 勘误：决策 7 的 `ClusterConfig` | FR-NET-011, FR-NET-001/002/005/008, INV-WS-014, OQ-015（decided）, OQ-028 |
| [ADR-0012](ADR-0012-no-anonymous-workspace-access.md) | 工作空间流量全部认证，取消匿名公开端口 | proposed | C-016, FR-NET-004, FR-WS-009, INV-WS-013, OQ-010（decided） |
| [ADR-0013](ADR-0013-idp-one-way-sync.md) | IdP 单向同步（登录时 + 周期目录同步），不提供 SCIM | proposed（决策 3 的映射目标由 ADR-0017 扩展；0.3.6 补充改变决策 4：IdP 重新启用后自动解封） | FR-IAM-009/014, INV-TEN-014, NG-012, OQ-011/029/030（decided） |
| [ADR-0014](ADR-0014-audit-tiered-persistence.md) | 审计分层持久化与 fail-closed：本地审计文件 + 事务 outbox + 外部 Sink | proposed；0.3.6 补充：本地审计文件总量上限、运维子命令写 L0；0.3.9 补充：`audit_outbox` 即 db outbox 中的审计行 | FR-OBS-001/009, FR-ADM-008, NFR-OBS-003, INV-OBS-005, OQ-019/031（decided） |
| [ADR-0015](ADR-0015-plugin-registration-and-call-wrapping.md) | 插件注册与调用包装：组装层显式注册 + 生成式装饰器（内置与外部一视同仁） | proposed；0.3.6 补充：长期流的包装语义；0.3.7 补充：长期流的保活义务 | FR-PLG-002, INV-PLG-002, AC-PLG-007 |
| [ADR-0016](ADR-0016-instance-identity-bootstrap.md) | 工作空间实例身份引导：Provider 提供的实例身份证明（K8s 投射 ServiceAccount token + TokenReview）；0.3.4 补充 Shard namespace 与归属校验 | proposed（设计存疑，随 OQ-044 复核）；**待重审**（OQ-044、OQ-055）；0.3.7 勘误：§后果的 namespace、Supervisor 无控制面服务身份 | NFR-SEC-010, INV-RT-008, AC-RT-013, FS-031, OQ-032（decided） |
| [ADR-0017](ADR-0017-authorization-model-v2.md) | 授权模型 v2：基础角色 + 附加角色绑定 + 平台角色绑定，权限并集；平台权限目录与职能委派；IdP 映射到附加/平台角色（可选开启） | proposed；0.3.6 补充：信任锚权限不可委派、team 端口权限与 token scope、授权事件闭集、决策 3 第 3 步更正、隐含权限；0.3.7 补充：Shard 入口字段归 `cluster.trust.manage`、邮件收件人范围、可委派写权限的常设审查；0.3.8 补充：`notification.manage` 只含 IDE 内规则与投递时的读权限过滤、镜像仓库凭据各作用域的权限、`providerHints` 键白名单、授予事务内停用自动关联 Identity；0.3.9 补充：每个 RPC 恰好一个权限（拆分 RPC）、归档相关权限；0.4.0 补充：每个 RPC 恰好一个授权声明（用户主体 `permission` / 服务身份 service 级 `principal`）、`workspace.settings.update`、Team 移动与所有权转移的发送与接收、退役相关权限与 `platform-workspace-operator`、IdP 的 `emailVerifiedPolicy` | FR-TEN-003/004/005/009/014/020~022, FR-IAM-003/009, FR-WS-009, FR-NET-003, FR-ADM-006, INV-TEN-013~018, INV-IAM-007, OQ-036~039（decided）, OQ-040 |
| [ADR-0018](ADR-0018-shard-unified-partition.md) | Shard 作为 Cluster 的统一分区单元：每个 Shard 一个 namespace、一组主备 Agent（本地选主，备用可关）、一个 Gateway；单一 Shard 流租约 + epoch；按 Shard 的所有权、健康与故障域；弱隔离 | proposed；0.3.6 补充：续约与获取两条语句、DB 侧 epoch fencing、supervisor 镜像跟随 Agent、无主对象经 Resync 发现、Cluster 强制退役、凭据轮换协议、残余风险 R7；0.3.7 补充：管理操作只写期望状态、`global_lease` 写回条件、Volume 目标状态、凭据代在回执后提升、`last_known_epoch` 上界、删除 `dedicated-nodes`、排空回调接口；0.3.8 补充：排空由 Shard 租约持有者的计时器推进（删除 `ShardDrainHandler`）、`shard_leases` 归 db 与凭据代移到 `shards`、删除 `dedicated-cluster`、`providerHints` 白名单、卷挂载可观察性与 R2、复用卷启动的有界等待、`global_lease` 任期标识；0.3.9 补充：排空只表示不再放置（删除排空通知与排空归档）、计划内退役经显式归档、恢复不选 `CORDONED`/`DRAINING`、`LockForBinding` 与统一加锁顺序；0.4.0 补充：计划内退役由管理员迁出路径保证可完成、强制退役不是退役手段、`LockShardStatus`、加锁顺序加入 `workspaces`/`volumes`；§11、§14 **待重审** | FR-RT-009/013~016, FR-NET-011, FR-WS-006, NFR-SCA-006, NFR-AVL-008, NFR-SEC-011, NFR-ISO-003, NFR-OPS-005, INV-RT-009~012, INV-IAM-006, INV-WS-014, OQ-041~043（decided）, OQ-044（deferred）, OQ-045~052, OQ-055, OQ-056 |
| [ADR-0019](ADR-0019-binaries-and-naming.md) | 二进制、子命令、镜像与组件命名：控制面单一二进制 `idekube-platform`（server/controller/gateway/all-in-one）+ 独立的 `idekube-agent`、`idekube-supervisor`（run/snapshot，快照辅助实例并入）与 CLI `idekube`；运维命令按凭据划分；组件名不带前缀；3 个镜像；官方外部插件 `idekube-plugin-<point>-<impl>` | proposed；0.3.6 补充：更正"接口不变"、子系统与模块名对应、指标命名、新增 `admin preflight`；0.3.7 补充：`admin preflight` 只是检查、不是保证 | FR-ADM-001/005/007/008, FR-NET-006, FR-PLG-003, FR-RT-006, FR-STO-002, NFR-OPS-001/002/003, NFR-PORT-002/003, C-005, A-007, AC-PLG-002 |
| [ADR-0020](ADR-0020-module-dependency-direction.md) | 模块依赖方向、横切类型位置与跨模块访问：分层 DAG（`db` ← `iam` ← `tenancy` ← `runtime`/`scm` ← `storage` ← `workspace` ← `gateway`）；`Tx`/`TenantScope`/幂等键归 `internal/core/db`；反向需求经发起方定义的回调接口或 outbox 事件 | proposed（0.3.6 新增）；0.3.7 补充：L0 内部顺序、observability 拆分与 Notifier 路径、排空回调接口、签发处理器位置、回调签名类型归属、无"admin 模块"；0.3.8 补充：租约表与写回谓词归 db、删除 `ShardDrainHandler` 与 `IsolationCommitments`、`IdentityLinkGuard`、事件载荷由 proto 定义、生成层与同层边、签发编排归 gateway 模块、未限定类型名规则、跨模块不变量的序列化点；0.3.9 补充：db 的 04 层规格、跨模块边界类型、`PlatformRoleReader`、`users` 行与绑定加锁的序列化点、L6 依赖勘误；0.4.0 补充：`RevocationWriter`、子树作用域由 tenancy 解析、`WorkspaceImpactReader`、`LockShardStatus` | NFR-ISO-001, INV-TEN-008, INV-PLG-001, FR-TEN-006, FR-RT-015/016, FR-STO-008 |
| [ADR-0021](ADR-0021-console-origin-isolation.md) | 控制台源与工作空间入口不重叠：写入与启动时校验、host-only `__Host-` 会话 cookie、Gateway 转发前剥离平台 cookie 与凭据头 | proposed（0.3.8 新增，REL-049）；0.3.9 补充：同源情形只由不重叠规则防护、主机名规范化、会话 cookie 只在控制台主机、`Authorization` 剥离规则；0.4.0 补充：请求主机的取值来源与可信代理 | NFR-SEC-009, FR-NET-003, INV-IAM-008 |
