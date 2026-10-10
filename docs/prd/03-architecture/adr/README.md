# 架构决策记录（ADR）索引

| 项目 | 值 |
|---|---|
| 标题 | ADR 索引 |
| 状态 | Draft |
| 版本 | 0.3.5 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [../architecture.md](../architecture.md) |

## 规则

- ADR 只追加，不删除；被替代时在原 ADR 顶部标注 `Superseded by ADR-xxxx`。
- 每个 ADR 包含：状态、背景、决策驱动因素、备选方案与权衡、决策、后果、关联需求。
- 状态 ∈ `proposed` / `accepted` / `deprecated` / `superseded`。

## 索引

| ID | 标题 | 状态 | 关联需求 |
|---|---|---|---|
| [ADR-0001](ADR-0001-runtime-provider-abstraction-and-agent-model.md) | 插件化 RuntimeProvider 抽象与 Agent 出站连接模式；0.3.4 补充指向 ADR-0018 | proposed（决策 4 与决策 5 的 per-team namespace superseded by ADR-0018） | FR-RT-001/003/012, C-004, C-006, G-004 |
| [ADR-0002](ADR-0002-identity-provider-abstraction.md) | 身份源抽象：内置 Identity Broker + IdP 插件接口 | proposed（SCIM 一句 superseded by ADR-0013） | FR-IAM-001/002/003, G-002 |
| [ADR-0003](ADR-0003-multi-tenancy-isolation-model.md) | 多租户隔离模型：Team 为租户单元、共享库 team_id 作用域、分级运行时隔离；0.3.4 补充 Shard namespace 标签隔离 | proposed（§租户层级与决策 5 superseded by ADR-0010；决策 3 的 per-team namespace superseded by ADR-0018） | FR-TEN-*, NFR-ISO-*, C-010 |
| [ADR-0004](ADR-0004-stateless-control-plane-and-state-store.md) | 控制面无状态化与状态存储：PostgreSQL 真相源 + 事务 outbox；0.3.0 补充指向 ADR-0014 | proposed | NFR-SCA-001, NFR-AVL-005, C-005, G-001 |
| [ADR-0005](ADR-0005-workspace-network-access.md) | 工作空间网络接入：统一 Gateway、子域名路由、per-workspace 凭据、direct/tunnel 双模 | proposed（决策 2 的 public 一句 superseded by ADR-0012；决策 3 的 G3/按 Cluster 配置 superseded by ADR-0011） | FR-NET-*, C-007, G-007 |
| [ADR-0006](ADR-0006-workspace-reconciliation-model.md) | 工作空间协调模型：期望/观察分离 + 连接亲和分片 Controller；0.3.4 补充租约单元改为 Shard | proposed（决策 2 的 `cluster_leases` superseded by ADR-0018） | FR-WS-012, FR-RT-008, NFR-OPS-006 |
| [ADR-0007](ADR-0007-plugin-mechanism.md) | 插件机制：内置注册 + 外部 gRPC 进程，不使用 Go plugin / WASM；0.3.0 补充 identity 插件第二宿主；0.3.1 补充指向 ADR-0015 | proposed | FR-PLG-*, G-006 |
| [ADR-0008](ADR-0008-api-style.md) | API 风格：protobuf + Connect 协议，REST/JSON 与 gRPC 同源 | proposed | FR-ADM-004/005, FR-WS-010 |
| [ADR-0009](ADR-0009-authorization-model.md) | 授权模型：内置 RBAC（角色 → 权限字符串），预留 AuthorizationHook；0.2.0 追加 §角色继承；0.3.0 补充 OQ-026 确认与 `workspace.update`；0.3.3 补充指向 ADR-0017 | proposed（决策 5 与补充 0.2.0 的 max 判定 superseded by ADR-0017） | FR-TEN-003/004/009/014, NFR-SEC-003 |
| [ADR-0010](ADR-0010-team-hierarchy.md) | Team 嵌套模型：Team 树（自引用）而非独立 Organization 实体；角色/配额/设置继承与级联规则 | proposed（§2 有效角色 max 作为授权依据的部分 superseded by ADR-0017） | FR-TEN-013~019, INV-TEN-009~013, OQ-003/025/026/027（decided） |
| [ADR-0011](ADR-0011-gateway-shards.md) | Gateway 分 Shard 部署：每个 Cluster 可有多个 Shard，每个 Shard 一个 Gateway；0.3.4 补充 Shard 为统一分区单元 | proposed（决策 1 由 ADR-0018 扩展；决策 2 的里程碑与决策 7 superseded by ADR-0018；决策 3 待 Gateway 重审，OQ-047） | FR-NET-011, FR-NET-001/002/005/008, INV-WS-014, OQ-015（decided）, OQ-028 |
| [ADR-0012](ADR-0012-no-anonymous-workspace-access.md) | 工作空间流量全部认证，取消匿名公开端口 | proposed | C-016, FR-NET-004, FR-WS-009, INV-WS-013, OQ-010（decided） |
| [ADR-0013](ADR-0013-idp-one-way-sync.md) | IdP 单向同步（登录时 + 周期目录同步），不提供 SCIM | proposed（决策 3 的映射目标由 ADR-0017 扩展） | FR-IAM-009/014, INV-TEN-014, NG-012, OQ-011（decided）, OQ-029, OQ-030 |
| [ADR-0014](ADR-0014-audit-tiered-persistence.md) | 审计分层持久化与 fail-closed：本地审计文件 + 事务 outbox + 外部 Sink | proposed | FR-OBS-001/009, NFR-OBS-003, INV-OBS-005, OQ-019（decided）, OQ-031 |
| [ADR-0015](ADR-0015-plugin-registration-and-call-wrapping.md) | 插件注册与调用包装：组装层显式注册 + 生成式装饰器（内置与外部一视同仁） | proposed | FR-PLG-002, INV-PLG-002, AC-PLG-007 |
| [ADR-0016](ADR-0016-instance-identity-bootstrap.md) | 工作空间实例身份引导：Provider 提供的实例身份证明（K8s 投射 ServiceAccount token + TokenReview）；0.3.4 补充 Shard namespace 与归属校验 | proposed（设计存疑，随 OQ-044 复核） | NFR-SEC-010, INV-RT-008, AC-RT-013, FS-031, OQ-032（decided） |
| [ADR-0017](ADR-0017-authorization-model-v2.md) | 授权模型 v2：基础角色 + 附加角色绑定 + 平台角色绑定，权限并集；平台权限目录与职能委派；IdP 映射到附加/平台角色（可选开启） | proposed | FR-TEN-003/004/005/009/014/020~022, FR-IAM-009, FR-ADM-006, INV-TEN-013~017, OQ-036~039（decided）, OQ-040 |
| [ADR-0018](ADR-0018-shard-unified-partition.md) | Shard 作为 Cluster 的统一分区单元：每个 Shard 一个 namespace、一组主备 Agent（本地选主，备用可关）、一个 Gateway；单一 Shard 流租约 + epoch；按 Shard 的所有权、健康与故障域；弱隔离 | proposed | FR-RT-013~015, FR-NET-011, FR-WS-023, NFR-SCA-006, NFR-AVL-008, NFR-SEC-011, NFR-ISO-003, INV-RT-009~011, INV-IAM-006, INV-WS-014, OQ-041~043（decided）, OQ-044（deferred）, OQ-045~052 |
| [ADR-0019](ADR-0019-binaries-and-naming.md) | 二进制、子命令、镜像与组件命名：控制面单一二进制 `idekube-platform`（server/controller/gateway/all-in-one）+ 独立的 `idekube-agent`、`idekube-supervisor`（run/snapshot，快照辅助实例并入）与 CLI `idekube`；运维命令按凭据划分；组件名不带前缀；3 个镜像；官方外部插件 `idekube-plugin-<point>-<impl>` | proposed | FR-ADM-001/005/007, FR-NET-006, FR-PLG-003, FR-RT-006, FR-STO-002, NFR-OPS-001/002/003, NFR-PORT-002/003, C-005, A-007, AC-PLG-002 |
