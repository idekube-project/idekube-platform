# ADR-0008：API 风格

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed；0.3.6 补充：首个发布之前直接删除被取代的契约；0.4.0 补充：按作用域拆分的 RPC 命名规则 |
| 日期 | 2026-10-10 |
| 关联需求 | FR-ADM-004, FR-ADM-005, FR-WS-010, FR-OBS-006, NFR-PERF-003 |

## 背景

需要为 Web 控制台、CLI、第三方集成、内部组件（Gateway、Agent）和插件提供 API。需决定协议与定义语言，避免维护两套 API。

## 备选方案

| 方案 | 评估 |
|---|---|
| A1 纯 REST（OpenAPI 手写） | 浏览器友好；但内部流式接口（Agent 双向流、状态订阅）REST 表达差；两套定义（REST + gRPC）易漂移 |
| A2 纯 gRPC（+ grpc-web 代理） | 内部优秀；浏览器需 Envoy 代理；第三方集成（curl）体验差 |
| A3（选定）protobuf 定义一切；公共 API 使用 **Connect 协议**（同一 handler 同时支持 gRPC、gRPC-Web、HTTP/1.1 + JSON）；由 proto 生成 OpenAPI 文档；内部与插件使用标准 gRPC | 单一定义；浏览器直接 JSON 调用；CLI 用生成客户端；流式用 server-streaming（SSE 兼容桥接） |
| A4 GraphQL | 控制台友好；但不适合内部流式与插件接口；查询复杂度治理成本高 |

## 决策

1. **A3**。所有 API 以 `proto/idekube/<module>/v1/*.proto` 定义；公共 API 以 Connect 暴露在 `/api/...`（同时提供 `/api/v1/...` 的 REST 风格路径别名用于文档与 curl，通过 `google.api.http` 注解生成）。
2. 版本化：包级 `v1`；破坏性变更 → `v2` 并行；字段只增不删（标记 `deprecated`）。
3. 错误模型：gRPC status code + `ErrorDetail{reason: "QUOTA_EXCEEDED", domain: "idekube", metadata{}}`；HTTP 映射标准（`ALREADY_EXISTS` → 409、`PERMISSION_DENIED` → 403、`FAILED_PRECONDITION` → 409 带 reason）。
4. 流式：`WatchWorkspace`（server-streaming）供 CLI；浏览器通过 Connect 的 fetch streaming 或 `/api/v1/workspaces/{id}/events` SSE 桥接。
5. 分页：统一 `pageSize` + `pageToken`（opaque cursor）；列表默认按 `createdAt desc`。
6. 幂等：写 RPC 支持 `Idempotency-Key` 头（24 h）。
7. 鉴权：`Authorization: Bearer <PAT|access>` 或 Cookie；每个 RPC 以 proto option `(idekube.authz).permission = "workspace.create"` 声明权限，由中间件执行（ADR-0009）。

## 后果

- 正面：一套定义生成服务端、Go/TS 客户端、OpenAPI；内部与公共 API 技术栈一致。
- 负面：REST 路径风格受 proto 注解约束，不如手写 REST 自由；团队需熟悉 Connect。

## 补充（0.3.6）：首个发布之前的契约清理

上游：评审发现 ARCH-040；仓库 `AGENTS.md`（"FIXME: as we are developing the v1 now, breaking changes are allowed"；"Remove dead code and stale tests instead of preserving dead contracts"）。

- 决策 2 的"字段只增不删（标记 `deprecated`）"自**首个带 tag 的发布**起生效。在此之前，被取代的字段、RPC 与枚举值直接删除，不保留 `deprecated` 项，以免把从未被使用过的契约带进生成代码、OpenAPI 与 TS 客户端。
- 据此清理（0.3.6）：runtime interfaces 中的 `ClusterConfig`、`RegisterResponse.config`、`ShardTunnelConfig`、`RotateAgentCredential`、`RegenerateRegistrationToken`、`Capabilities.namespace_strategies`、`IsolationSpec.namespace_strategy`、`CreateInstanceRequest.team_slug`、`CreateVolumeRequest.team_slug`、`Hello.local_config_digest`、`ShardConfig.provider_config_digest`。
- 首个发布之后，破坏性变更仍按决策 2 走并行的 `v2`。

## 补充（0.4.0）：按作用域拆分的 RPC 命名

上游：用户 2026-10-19 裁决 7；评审发现 ARCH-078（`reviews/2026-10-19-architecture-v0.3.9.md`）。本补充只追加。

1. **规则**：同一资源按作用域拆分出的多个 RPC 一律命名为 `<Verb><Scope><Noun>`，`Scope ∈ {My, Team, Platform}`——`My` 指只作用于调用者本人，`Team` 指以请求中的 Team 为作用域，`Platform` 指不限 Team 的平台作用域。只有单一作用域的 RPC 不加限定词（如 `GetTeam`、`CreateChildTeam`、`SendTeam`）。同一概念的缩写只有一种大小写：`IDE`、`SSH`、`PAT`、`URL` 等首字母缩写在 RPC、消息与字段的 Go/TS 名中全部大写（`ListIDERules`），不写作 `Ide`。
2. **据此改名**（首个 tag 之前，按 0.3.6 补充直接替换、不保留旧名）：`QueryAuditEvents`/`ExportAuditEvents`/`GetAuditEvent` → `QueryTeamAuditEvents`/`ExportTeamAuditEvents`/`GetTeamAuditEvent`；`ExportUsage` → `ExportTeamUsage`；`ListUserEnvVars`/`SetUserEnvVar`/`DeleteUserEnvVar` → `ListMyEnvVars`/`SetMyEnvVar`/`DeleteMyEnvVar`；`ListTeams` → `ListMyTeams`；`ListAllTeams` → `ListPlatformTeams`；`CreateRootTeam` → `CreateMyRootTeam`；`AdminCreateRootTeam` → `CreatePlatformRootTeam`；`GetEffectiveRole` → `GetTeamEffectiveRole`；`ListIdeRules`/`UpsertIdeRule`/`DeleteIdeRule`/`TestIdeRule` → `ListIDERules`/`UpsertIDERule`/`DeleteIDERule`/`TestIDERule`。两个根 Team RPC 使用各自的请求消息（不含 `parent_team_id`）。已删除 `TransferWorkspace` 与 `MoveTeam`（由发送与接收两步取代，ADR-0017 补充 0.4.0 第 3 条）。
3. **常设检查**（traceability §6）：按作用域拆分的 RPC 名符合本规则；proto 中不出现 `Ide[A-Z]`；旧名只出现在变更记录与删除说明中。

需同步的工件：tenancy/workspace/observability interfaces、FR-TEN-020、AC、implementation-plan、traceability §6。
