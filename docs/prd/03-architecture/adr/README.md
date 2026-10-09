# 架构决策记录（ADR）索引

| 项目 | 值 |
|---|---|
| 标题 | ADR 索引 |
| 状态 | Draft |
| 版本 | 0.2.0 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [../architecture.md](../architecture.md) |

## 规则

- ADR 只追加，不删除；被替代时在原 ADR 顶部标注 `Superseded by ADR-xxxx`。
- 每个 ADR 包含：状态、背景、决策驱动因素、备选方案与权衡、决策、后果、关联需求。
- 状态 ∈ `proposed` / `accepted` / `deprecated` / `superseded`。

## 索引

| ID | 标题 | 状态 | 关联需求 |
|---|---|---|---|
| [ADR-0001](ADR-0001-runtime-provider-abstraction-and-agent-model.md) | 插件化 RuntimeProvider 抽象与 Agent 出站连接模式 | proposed | FR-RT-001/003/012, C-004, C-006, G-004 |
| [ADR-0002](ADR-0002-identity-provider-abstraction.md) | 身份源抽象：内置 Identity Broker + IdP 插件接口 | proposed | FR-IAM-001/002/003, G-002 |
| [ADR-0003](ADR-0003-multi-tenancy-isolation-model.md) | 多租户隔离模型：Team 为租户单元、共享库 team_id 作用域、分级运行时隔离 | proposed | FR-TEN-*, NFR-ISO-*, C-010 |
| [ADR-0004](ADR-0004-stateless-control-plane-and-state-store.md) | 控制面无状态化与状态存储：PostgreSQL 真相源 + 事务 outbox | proposed | NFR-SCA-001, NFR-AVL-005, C-005, G-001 |
| [ADR-0005](ADR-0005-workspace-network-access.md) | 工作空间网络接入：统一 Gateway、子域名路由、per-workspace 凭据、direct/tunnel 双模 | proposed | FR-NET-*, C-007, G-007 |
| [ADR-0006](ADR-0006-workspace-reconciliation-model.md) | 工作空间协调模型：期望/观察分离 + 连接亲和分片 Controller | proposed | FR-WS-012, FR-RT-008, NFR-OPS-006 |
| [ADR-0007](ADR-0007-plugin-mechanism.md) | 插件机制：内置注册 + 外部 gRPC 进程，不使用 Go plugin / WASM | proposed | FR-PLG-*, G-006 |
| [ADR-0008](ADR-0008-api-style.md) | API 风格：protobuf + Connect 协议，REST/JSON 与 gRPC 同源 | proposed | FR-ADM-004/005, FR-WS-010 |
| [ADR-0009](ADR-0009-authorization-model.md) | 授权模型：内置 RBAC（角色 → 权限字符串），预留 AuthorizationHook；0.2.0 追加 §角色继承 | proposed | FR-TEN-003/004/009/014, NFR-SEC-003 |
| [ADR-0010](ADR-0010-team-hierarchy.md) | Team 嵌套模型：Team 树（自引用）而非独立 Organization 实体；角色/配额/设置继承与级联规则 | proposed | FR-TEN-013~019, INV-TEN-009~013, OQ-003（decided） |
