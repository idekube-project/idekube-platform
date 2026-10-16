# 非功能需求

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 非功能需求 |
| 状态 | Draft |
| 版本 | 0.4.0 |
| 最后更新 | 2026-10-19 |
| 上游依赖 | [system-prd.md](system-prd.md), [../00-vision/goals.md](../00-vision/goals.md), [../00-vision/constraints.md](../00-vision/constraints.md) |

> 0.4.0 变更：NFR-OPS-001 的安装文档写明"共享 PostgreSQL 实例上的长事务会推迟平台事件的可见时间"与数据库会话超时的配置项，平台不要求独占实例（用户裁决 3，ARCH-073、REL-069，db spec §4.5）；NFR-SEC-009 写明请求主机只在可信代理来源上取自转发头（REL-072，ADR-0021 补充 0.4.0）。
> 0.3.9 变更：NFR-SEC-009 写明主机名规范化比较、server 只在控制台主机上签发与接受会话 cookie、单一监听按主机分流，并更正"三层互相独立"——同源情形下只有不重叠规则是防线（用户裁决 6，REL-058、ARCH-070）。
> 0.3.8 变更：改写 NFR-SEC-009（控制台会话 cookie 的承诺写明其前提——控制台主机与工作空间入口不重叠的校验、host-only 与 `__Host-` 前缀、Gateway 剥离平台 cookie 与凭据头，REL-049，ADR-0021）、NFR-ISO-003（删除 `dedicated-cluster` 与 `isolationLevel`，Cluster–Team 绑定只是调度范围，用户裁决）、NFR-OPS-005（Supervisor 不与控制面通信，兼容窗口只在 Agent 与 Supervisor 之间，ARCH-059 (10)）。
> 0.3.7 变更：改写 NFR-SEC-002（KMS 中断期间的升级保护改为 `maxUnavailable=0` 加启动中副本 fail-closed 的 readiness，`admin preflight` 不再作为保证，REL-045）、NFR-SEC-005（凭据代在轮换回执后才提升，REL-041）、NFR-SEC-009（删除"IDE 子域与控制台域隔离 cookie"可防止工作空间之间泄漏的含义，工作空间之间的浏览器隔离见 FR-NET-013，REL-040）、NFR-ISO-003（删除 `dedicated-nodes`，`dedicated-cluster` 的承诺范围与变更时重新校验，PR-032/REL-043）；更正下行 0.3.6 变更说明中"NFR-AVL-001 拆分"的表述：NFR-AVL-001 未拆分，仍为单一 P1（PR-035）。
> 0.3.6 变更：NFR-SCA-001 拆分优先级与里程碑（PR-023；原文误写为"NFR-SCA-001、NFR-AVL-001"，0.3.7 更正）；改写 NFR-SEC-002（KMS 不健康时的降级与禁止滚动重启，REL-033）、NFR-SEC-005（工作空间访问 token 的 scope、Agent 凭据轮换协议）、NFR-ISO-003（隔离级别的执行规则，PR-024）、NFR-OPS-003（命令名）、NFR-OPS-004（RPO/RTO 推迟至 OQ-053）、NFR-OPS-005（Agent ↔ Supervisor 兼容窗口，ARCH-022）；新增 NFR-OBS-005（数据面 SLI，REL-032）。
> 所有数值指标除非注明"用户"来源，否则均为 **[Assumption]**（A-002、A-010），需用户确认。验证方法：`PT` 性能测试、`CT` 混沌/故障注入测试、`ST` 安全测试/渗透、`AT` 自动化测试、`RV` 评审、`IT` 集成测试。

## SCA 可扩展性（Scalability）

| ID | 描述 | 理由 | 优先级 | 来源 | 验证 |
|---|---|---|---|---|---|
| NFR-SCA-001 | 控制面所有组件（API Server、Workspace Controller、Gateway、Audit Dispatcher）可多副本运行；API Server 完全无状态；Gateway 按 Shard 部署（每 Shard 一个逻辑 Gateway，ADR-0011），除本地审计文件（ADR-0014）外无状态；Controller 通过 leader election 或分片保证单写者。2 → 4 副本时，API 吞吐提升 ≥ 1.8x。 | G-001 | P0（多副本可运行、单写者成立，MS-01）P1（吞吐线性度 PT，MS-02；0.3.6 拆分，PR-023） | 用户 | IT, PT |
| NFR-SCA-002 | 单平台目标规模：≥ 10,000 用户、≥ 1,000 Team、≥ 5,000 并发 `RUNNING` 工作空间、≥ 50,000 总工作空间（含停止/归档）、≥ 20 Cluster。 | C-015 | P1 | 用户（OQ-006 裁决 2026-10-10） | PT |
| NFR-SCA-003 | API 稳态吞吐 ≥ 500 req/s（3 副本，不含 Gateway 数据流量）；状态订阅连接 ≥ 10,000 并发。 | 控制台/CLI 负载 | P1 | 假设 | PT |
| NFR-SCA-004 | Gateway 单副本 ≥ 5,000 并发 WebSocket 连接、≥ 1 Gbps 转发吞吐；每个 Shard 的 Gateway 可通过增加副本线性扩展（无会话粘性要求）。 | IDE 流量 | P1 | 假设 | PT |
| NFR-SCA-005 | 数据库为唯一潜在单点扩展瓶颈；schema 设计所有热表以 `team_id` 为前导索引，为未来按 Team 分片预留。 | 远期 | P2 | 推导 | RV |
| NFR-SCA-006 | **每个 Shard 的 Agent 处理规模**（0.3.4，ADR-0018）：单个 Shard 内工作空间实例数 ≤ `runtime.maxInstancesPerShard`（默认 2,000 [Assumption]）时，Provider 观察到的实例状态变化从发生到上报控制面的延迟 P95 ≤ 5 s [Assumption]，切换或重连后的 Resync ≤ 30 s（与 NFR-AVL-003 一致）；达到上限的 Shard 不再被 Scheduler 选为新绑定，并告警。数值经 MS-03 压测校准（A-013）。 | 用户 2026-10-10 裁决 OQ-042：API Server 负载与对象过多拖慢事件处理 | P2 | 用户（驱动）+ 假设（数值） | PT |

## AVL 可用性与可靠性（Availability）

| ID | 描述 | 理由 | 优先级 | 来源 | 验证 |
|---|---|---|---|---|---|
| NFR-AVL-001 | 控制面月可用性目标 99.9%（按 API 成功率计）；依赖的数据库 HA 由部署方提供。 | 企业 SLA | P1 | 假设 | 监控（AC-NFR-AVL-001） |
| NFR-AVL-002 | **控制面降级**：控制面（API/DB）不可用时，已 `RUNNING` 的工作空间对已认证用户继续可访问 ≥ 15 分钟（Gateway 本地缓存路由与 JWKS，FR-NET-010）；新建/启动/停止不可用并返回明确错误；Supervisor 心跳缓冲不导致工作空间被误停；Gateway 的访问审计写入本地审计文件，控制面恢复后补传（ADR-0014）。 | UG-06 | P0 | 推导 | CT |
| NFR-AVL-003 | 某个 Shard 的活跃 Agent 与控制面断连 ≤ 10 分钟时：无状态丢失，Agent 继续中继本 Shard 的 Supervisor，重连后 ≤ 30 s 内完成本 Shard 的全量对账；断连期间不向用户显示工作空间为失败，而是 `condition: AgentUnreachable`（0.3.4 取代 `ClusterUnreachable`）；同 Cluster 其他 Shard 的工作空间不受影响。 | C-006 | P0 | 推导 | CT |
| NFR-AVL-004 | 控制面组件支持滚动升级，升级期间 API 可用、运行中工作空间不受影响、进行中的状态转换在新实例上继续（协调器基于真相源重建状态）。 | 零停机 | P1 | 推导 | IT |
| NFR-AVL-005 | 任一控制面组件崩溃重启后 ≤ 60 s 恢复完整功能；进行中的工作空间转换具备幂等重试（at-least-once + 幂等 Provider 调用）。 | 自愈 | P0 | 推导 | CT |
| NFR-AVL-006 | 数据持久性：工作空间持久卷与快照在控制面任何故障下不丢失；平台不得在未确认快照上传成功前删除卷（归档原子性）。 | UG-02 | P0 | 推导 | AT, CT |
| NFR-AVL-007 | 协调器对每个工作空间的转换有超时（`PROVISIONING` 默认 10 min、`STOPPING` 默认 2 min [Assumption]），超时进入 `FAILED` 并清理，不允许无限期 `PENDING`。 | 无僵尸 | P0 | 推导 | AT |
| NFR-AVL-008 | **Shard 内 Agent 主备切换**（0.3.4，ADR-0018）：开启备用时，活跃 Agent 失效（进程崩溃、Pod 驱逐、失去本地 leadership）后，备用在 ≤ 本地 Lease 时长（默认 15 s [Assumption]）内成为 leader，并在其后 ≤ 30 s 内完成控制面租约获取与 Resync；切换期间任何时刻至多一个 Agent 服务（INV-RT-009）；运行中的工作空间不因切换被停止（切换宽限窗口内的 Supervisor 心跳缺失不计入 FS-005）；tunnel 模式下 IDE 会话中断 ≤ 60 s [Assumption]；控制面滚动升级不触发 Agent 切换。 | 单执行者与可用性（Round 1 REL-004/005/006） | P1 | 推导 | CT |

## SEC 安全（Security）

| ID | 描述 | 理由 | 优先级 | 来源 | 验证 |
|---|---|---|---|---|---|
| NFR-SEC-001 | 所有组件间通信 TLS（Agent ↔ 控制面 mTLS 或 token + TLS；Gateway ↔ Supervisor 可选 TLS，默认在 `tunnel` 模式下加密；direct 模式是否强制 TLS 见 OQ-033，deferred）；对外仅 HTTPS：TLS 可在 Gateway 终止，也可由上游 Ingress/负载均衡终止（FR-NET-007），无论哪种方式用户访问入口一律为 HTTPS，上游终止时 Gateway 只信任来自 `trustedProxies` 的 `X-Forwarded-*`。 | 基线 | P0 | 推导 | ST |
| NFR-SEC-002 | 所有机密（密码哈希、OAuth token、PAT 哈希、registry 凭据、secret env、agent token）在数据库中加密（信封加密，主密钥来自 `KeyProvider`：本地文件/KMS 插件）；PAT 与会话令牌只存哈希。KeyProvider 不可用时（0.3.6，REL-033）：进程启动 fail-closed（不变）；运行中进程使用内存中的已解密 DEK 缓存（`crypto.dekCacheTTL`，默认 1 h [Assumption]）与启动时解密的签名私钥继续服务；`/readyz`：已完成密钥加载的运行中进程只报告 KeyProvider 状态、不因此摘除自身；启动中尚未完成签名私钥与 DEK 加载的进程不就绪（fail-closed）。0.3.7 更正（REL-045）：Helm 为 server/controller/gateway 设 `maxUnavailable: 0`（`maxSurge ≥ 1`），新副本就绪前不终止旧副本，因此 KMS 中断期间的 `helm upgrade`、`helm rollback`、`kubectl rollout restart` 都只会使滚动停滞、不会减少可用副本；`idekube-platform admin preflight` 保留为可选的升级前只读检查，**不是**保证（`--no-hooks`、回滚与 rollout restart 都绕过它）。残余风险：崩溃、OOM、节点故障等非计划重启无法阻止；compose 与 `all-in-one` 单实例部署没有滚动重叠，重启即不可用（FS-047）。紧急覆盖：运维确需在 KMS 恢复前替换副本时，按 runbook 临时调大 `maxUnavailable` 或删除旧 Pod，代价是被替换的副本在 KMS 恢复前不可用。 | C-009 | P0 | 推导 + 用户（2026-10-15） | ST, RV, CT |
| NFR-SEC-003 | 授权**默认拒绝**；每个 API 端点声明所需权限；授权判定在 API 层统一执行且可审计；每次判定可解释其授予来源（基础角色 / 附加角色绑定 / 平台角色绑定、是否继承），记录于审计 `details.via` 并可经 `GetMyEffectiveRole`/`GetTeamEffectiveRole` 查询（FR-TEN-021，ADR-0017）；跨 Team 访问测试 100% 拒绝。 | G-005 | P0 | 推导 | AT, ST |
| NFR-SEC-004 | 工作空间隔离：默认非 root（或 user namespace）、禁止特权、禁止 hostPath/hostNetwork、默认 seccomp `RuntimeDefault`、工作空间间网络默认拒绝、仅允许访问 Gateway/控制面 Supervisor API 与出站互联网（可按 Team 限制出站）。 | C-010 | P0 | 推导 | ST |
| NFR-SEC-005 | 令牌生命周期：access token ≤ 15 min，refresh 可撤销；工作空间访问 cookie 绑定 `workspaceId` 且 ≤ 24 h，带 `scope ∈ {full, team-ports}`（0.3.6，INV-IAM-007）；Supervisor 持有的工作空间令牌仅能操作本实例；Agent 凭据按 Shard 签发（主备共享）且可轮换，轮换按 ADR-0018 补充 0.3.6 §8 的协议进行（新凭据经流下发、leader 条件更新 Secret、可立即吊销；0.3.7 更正：新凭据代在 leader 回执后才成为唯一可获取租约的凭据代，回执前新旧两代都可获取，REL-041）；Gateway 服务凭据按 Shard 限定且可轮换（ADR-0011）。 | 最小权限 | P0 | 推导 | AT |
| NFR-SEC-006 | 供应链：发布镜像签名（cosign）、SBOM、CVE 扫描门禁；Supervisor 二进制校验和固定。 | 企业采购要求 | P1 | 推导 | RV |
| NFR-SEC-007 | 登录与令牌端点限流（如每 IP 10 次/分钟 [Assumption]）；本地账号登录失败 N 次锁定；所有拒绝记录审计。 | 暴力破解防护 | P1 | 推导 | ST |
| NFR-SEC-008 | 平台不记录用户工作空间内文件内容或终端输入；日志中不出现任何机密（自动脱敏）。 | 隐私 | P0 | 推导 | RV |
| NFR-SEC-009 | 控制台的 Web 安全基线：CSRF 防护（SameSite + 自定义头）、CSP、HSTS；控制台会话 cookie 永不发送到工作空间入口，工作空间访问 cookie 的 `Domain` 只限该工作空间的 host（subdomain 模式）。**这一承诺的前提**（0.3.8，REL-049，ADR-0021）：(1) 控制台主机不得等于任何非 `DECOMMISSIONED` Shard 的 `pathHost`，也不得等于任何非 `DECOMMISSIONED` Shard 的 `workspaceDomain` 或位于其下（`*.<workspaceDomain>`）；比较前把两侧主机名规范化（转小写、去掉末尾的点、IDN 转为 A-label、忽略端口；IP 字面量按地址比较，0.3.9，REL-058）；`CreateCluster`/`CreateShard`/`UpdateShardEntry` 拒绝这样的配置（`SHARD_HOST_CONFLICTS_CONSOLE`），server 与 Gateway 启动时以及 `admin preflight` 用同一实现校验，不满足即启动失败；(2) 控制台会话 cookie 为 host-only（不设 `Domain`）并带 `__Host-` 前缀、`Secure`、`Path=/`；server 只在 `auth.consoleUrl` 的主机上签发与接受会话 cookie，`all-in-one` 与 compose 的单一监听按请求主机精确分流控制台与 Gateway 流量，未知主机不落到控制台（0.3.9，REL-058）；请求主机默认只取 `Host`/`:authority`，只有来自可信代理来源（`auth.trustedProxies`）的连接才采用转发主机头（0.4.0，REL-072）；(3) Gateway 转发到工作空间之前剥离平台 cookie（控制台会话 cookie 与工作空间访问 cookie）以及携带平台凭据的 `Authorization` 头（识别规则见 ADR-0021 补充 0.3.9）。控制台与工作空间同源时 (2)(3) 不提供隔离，(1) 是根本防线（0.3.9 更正，REL-058）。这只防止控制台会话被工作空间读取或携带，**不提供工作空间之间的浏览器隔离**：path 模式下所有工作空间同源，subdomain 模式下所有工作空间同站点，工作空间之间的隔离是 Gateway 的待设计要求（FR-NET-013，OQ-054 第 5 项；0.3.7 更正，REL-040）。 | Web 安全 | P0 | 推导 | ST |
| NFR-SEC-010 | **机密落地规则**（用户 2026-10-10 裁决："不随意保存 secret"）：(1) 工作空间机密（secret 环境变量、git/SCM 凭据、实例 token、工作空间 token、对象存储预签名 URL）不得写入任何 K8s Secret、ConfigMap、Pod spec、镜像、节点或卷上的文件、日志与审计；只以信封加密形式存于 DB（NFR-SEC-002），经 TLS 流下发，在 Agent / Supervisor 内存中持有，由 Supervisor 注入其启动的进程环境。(2) 唯一例外是镜像拉取凭据：kubelet 拉镜像只能读取 Secret，因此以 `kubernetes.io/dockerconfigjson` Secret `idk-pull-<instanceId>`（`ownerReferences` 指向 Pod，随 Pod 回收）存在；它不属于工作空间机密环境变量。(3) 平台组件自身凭据（DB DSN、KEK、Agent/Gateway 服务凭据、Agent 注册令牌、插件令牌）由部署方以 K8s Secret 或 CI secret 提供（Agent 凭据由 Shard 内的 leader 兑换注册令牌后以 create-only 写入其 namespace 的 Secret `idk-agent-credential`，只有 Agent 的 ServiceAccount 可读，0.3.4），配置以 `${env:}`/`${file:}` 引用，绝不提交到仓库、绝不进入工作空间。(4) DB 中的响应缓存（如幂等表）不得保存一次性明文。(5) 实例身份证明不属于工作空间机密：K8s 下为 kubelet 投射的 ServiceAccount token（平台专用 audience、`expirationSeconds: 600`、不入 etcd、不是 Secret 对象、绑定 Pod），只用于向 Agent 证明"我是这个实例"，不能访问集群 API（用户 2026-10-10 裁决 OQ-032，ADR-0016）。 | C-009；用户裁决 | P0 | 用户 + 推导 | ST, RV |
| NFR-SEC-011 | **Agent 权限限定在 Shard 作用域**（0.3.4，ADR-0018）：Agent 的 namespaced 权限只在其 Shard 作用域内授予（K8s：Role/RoleBinding，覆盖 pods、persistentvolumeclaims、`idk-pull-*` 与自身凭据 Secret、`idk-workspace` ServiceAccount、networkpolicies、jobs、events 只读、leases）；Agent 不创建、不修改作用域对象本身（K8s 不创建 namespace）；集群级权限仅限当前基线的 `tokenreviews: create`（实例身份校验，ADR-0016）与可选的只读 nodes（容量）——下限待用户随 Supervisor 身份设计复核时裁决（OQ-044，deferred）；安装文档给出完整权限清单，`kubectl auth can-i --list` 结果与清单一致。 | 最小权限；OQ-042/043 | P0 | 推导 | ST |

## OBS 可观测性（Observability）

| ID | 描述 | 理由 | 优先级 | 来源 | 验证 |
|---|---|---|---|---|---|
| NFR-OBS-001 | 每个组件 100% 暴露 Prometheus 指标（FR-OBS-002）；关键 SLI（API 成功率/延迟、工作空间启动成功率/时长、Gateway 错误率、Agent 连接状态）有预置 Grafana 仪表盘与告警规则样例。 | 运维 | P0 | 推导 | RV |
| NFR-OBS-002 | 任一用户可见的错误都能通过 `requestId` 在日志中定位到完整链路；日志保留由部署方决定。 | 排障 | P0 | 推导 | MT |
| NFR-OBS-003 | 审计事件完整性：所有写 API 100% 产生审计事件；每个审计事件在操作对外生效前已持久写入其强制层（DB 写路径：同一数据库事务的 outbox；Gateway 访问：本地审计文件），强制层写失败则操作失败（fail-closed，用户确认 OQ-019）；L0 → L1、L1 → 外部 Sink 均为 at-least-once，以事件 `id` 去重（ADR-0014）。 | C-008 | P0 | 用户 + 推导 | AT, CT |
| NFR-OBS-004 | 工作空间状态变化到控制台/CLI 可见的延迟 P95 ≤ 2 s。 | UX | P1 | 假设 | PT |
| NFR-OBS-005 | **数据面 SLI**（0.3.6 新增，REL-032）：平台按 Shard 计算并暴露以下 SLI：工作空间启动成功率（扣除用户侧错误，如镜像不存在、仓库无权限）、已运行工作空间的 IDE 可达率（每 Shard 的合成探测，探测使用专用测试工作空间与服务身份）、Agent 切换时长（从旧租约失效到新持有者完成 Resync）、撤销传播时延（从撤销提交到 Gateway 拒绝新请求）。目标值 `Unknown`，由用户在 MS-02 试点后确认（OQ-059）；在此之前只测量与上报，不作承诺。 | 判断 Shard 化、主备与降级设计是否够用 | P1 | 推导 | AT, 监控 |

## ISO 多租户隔离（Isolation）

| ID | 描述 | 理由 | 优先级 | 来源 | 验证 |
|---|---|---|---|---|---|
| NFR-ISO-001 | 数据层隔离：所有租户资源表包含 `team_id`，所有查询由 repository 层强制注入 `team_id` 条件（禁止绕过）；持有平台角色者（`platform-admin`、`platform-auditor`、`platform-workspace-operator` 等，FR-TEN-020）的跨 Team 查询走显式的"全局"路径并审计。 | G-005 | P0 | 推导 | RV, AT |
| NFR-ISO-002 | 配额强制：配额检查与资源创建在同一事务中（或使用数据库级计数约束），并发创建不可突破配额（100 并发创建仅 `maxWorkspaces` 个成功）。 | 治理 | P0 | 推导 | AT |
| NFR-ISO-003 | 运行时 Team 隔离（0.3.8 改写：用户裁决删除 `dedicated-cluster` 概念，平台不再提供按 Team 选择的隔离级别，`TeamSettings.isolationLevel` 删除）：全部 Team 的工作空间共用 Shard 的 Provider 作用域（K8s 为一个 Shard namespace），以按 Team 标签的 NetworkPolicy 与 Provider 层跨 Team 引用校验（INV-RT-011）隔离（用户 2026-10-10 裁决 OQ-043 接受弱隔离）。前提：Shard namespace 由平台独占（除 Agent 外无人可 create pods、get/list secrets、exec，安装时自检）；失去 per-team ResourceQuota 二道防线（平台配额仍为主防线）。Cluster 侧 `boundTeamIds` 与 Team 侧 `boundClusterIds`（OQ-008）只是**调度范围**：它们决定新的工作空间可以放到哪些 Cluster，修改只影响此后的调度（已绑定 Shard 的工作空间在卷存续期间不迁移），平台不据此作任何隔离承诺，也不在修改时做承诺校验。WorkspaceClass 的 `providerExtensions` 与 Shard 的 `providerHints` 同样只表达放置与资源偏好。Shard 不声明隔离能力（INV-RT-004）。0.3.7 删除 `dedicated-nodes`、0.3.8 删除 `dedicated-cluster`（PR-032/REL-043/ARCH-055/PR-040）。 | 企业分级；弱隔离为用户裁决 | P1 | 推导 + 用户（OQ-043；2026-10-16、2026-10-17） | IT, ST |
| NFR-ISO-004 | 噪声邻居：工作空间资源由 class 的 requests/limits 严格限制；Gateway 每工作空间带宽/连接上限（FR-NET-009）；单 Team 的 API 调用限流独立计数。 | 公平性 | P1 | 推导 | PT |

## PERF 性能（Performance）

| ID | 描述 | 理由 | 优先级 | 来源 | 验证 |
|---|---|---|---|---|---|
| NFR-PERF-001 | 冷创建（新工作空间、镜像已在节点缓存、仓库 < 100 MB）至 IDE 可交互：P50 ≤ 60 s，P95 ≤ 180 s。 | A-010 | P0 | 假设 | PT |
| NFR-PERF-002 | 热启动（`STOPPED` → `RUNNING`，卷已存在）至 IDE 可交互：P50 ≤ 10 s，P95 ≤ 30 s。 | A-010 | P0 | 假设 | PT |
| NFR-PERF-003 | 控制面 API 延迟（读）P95 ≤ 200 ms，（写）P95 ≤ 500 ms（不含 Provider 异步操作）。 | UX | P1 | 假设 | PT |
| NFR-PERF-004 | Gateway 引入的额外延迟 P95 ≤ 10 ms（direct 模式），≤ 30 ms（tunnel 模式）。 | IDE 手感 | P1 | 假设 | PT |
| NFR-PERF-005 | `stop` 请求至 `STOPPED` ≤ 45 s（含 30 s 优雅期）；`RUNNING` 时 1 GiB 持久目录快照 ≤ 2 min。 | UX | P1 | 假设 | PT |
| NFR-PERF-006 | 归档恢复 1 GiB ≤ 2 min（S3 同区域）。 | UX | P1 | 假设 | PT |

## OPS 可运维性（Operability）

| ID | 描述 | 理由 | 优先级 | 来源 | 验证 |
|---|---|---|---|---|---|
| NFR-OPS-001 | 官方分发：Helm Chart（控制面）、Helm Chart（Runtime Agent）、Docker Compose（单机）、单二进制；`make dev-up` 在 kind/k3d 上 ≤ 10 min 起全栈（G-009）。安装文档（0.4.0，用户裁决 3）写明：平台不要求独占 PostgreSQL 实例，但提交水位是实例级的，同一实例上其他数据库或会话中长时间运行的写事务会推迟平台事件（审计外发、通知、用量、路由与状态推送）的可见时间（不丢失；撤销不受影响）；平台连接的会话超时（`db.session.*`）与 `admin preflight` 的相关检查见 db spec §4.5。 | G-009, C-005 | P0（Helm + 二进制）P1（Compose） | 推导 | IT |
| NFR-OPS-002 | 配置有 JSON Schema，`idekube-platform config validate` 可离线校验（平台侧运维子命令，ADR-0019）；错误信息包含路径与修复建议。 | 可运维 | P0 | 推导 | AT |
| NFR-OPS-003 | 数据库迁移版本化、幂等、可前向；提供平台侧运维子命令 `idekube-platform migrate status`/`migrate up`（ADR-0019，FR-ADM-008）。 | 升级 | P0 | 推导 | AT |
| NFR-OPS-004 | 提供备份/恢复指南：备份 = 数据库 + 对象存储 + 主密钥；恢复后系统通过对账自动纠正与 Runtime 的差异；恢复后先暂停孤儿卷 GC 再对账（FR-STO-008）；Shard 租约的 epoch 在恢复后仍单调（INV-RT-012）。DB 的 RPO/RTO、是否要求同步复制、以及 DR 后安全状态（挂起、会话撤销、角色撤销、凭据轮换）的重建流程，依赖"平台状态是否继续不用 CRD、以 PostgreSQL 为唯一事实来源"的重新审视，**推迟**至 OQ-053（用户 2026-10-15 裁决）；在此之前不承诺 RPO/RTO 数值。 | 灾备 | P1 | 推导 + 用户（2026-10-15） | MT（AC-NFR-OPS-004） |
| NFR-OPS-005 | 版本兼容：控制面 vN 兼容 Agent vN-1（协议版本协商）；Supervisor 不与控制面通信（FR-IAM-012），它的兼容窗口只在 Agent 与 Supervisor 之间：Agent vN 接受 Supervisor vN 与 vN-1（0.3.8 更正，ARCH-059 (10)）（0.3.6，ARCH-022：supervisor 镜像默认跟随 Agent 发布版本），超出窗口的 `Register` 被拒（`INCOMPATIBLE_SUPERVISOR`），运行中的旧 Supervisor 加 condition `SupervisorOutdated` 而不被强制停止；不兼容时 Agent 明确拒绝并上报。 | 滚动升级 | P1 | 推导 + 用户（2026-10-15） | IT |
| NFR-OPS-006 | 控制面重启后不需要人工干预即可恢复所有进行中的工作空间转换（基于数据库中的期望状态与 Runtime 的实际状态对账）。 | 自愈 | P0 | 推导 | CT |
| NFR-OPS-007 | 所有后台任务（GC、归档、对账、审计投递）有可配置周期、可手动触发、有执行指标与最近一次结果。 | 可见性 | P1 | 推导 | AT |

## PORT 可移植性（Portability）

| ID | 描述 | 理由 | 优先级 | 来源 | 验证 |
|---|---|---|---|---|---|
| NFR-PORT-001 | 核心代码不依赖任何云厂商 SDK；云特定能力（KMS、DNS、对象存储优化）均通过插件。 | C-003 | P0 | 推导 | RV |
| NFR-PORT-002 | 气隙部署：所有镜像可镜像到内网 registry；无运行时外网调用（禁止遥测上报默认开启）；文档提供离线安装清单。 | G-011 | P1 | 推导 | MT |
| NFR-PORT-003 | 控制面与 Agent/Supervisor 提供 `linux/amd64` 与 `linux/arm64` 构建。 | 异构硬件 | P1 | 推导 | AT |
| NFR-PORT-004 | Kubernetes Provider 支持 K8s 1.27–当前最新 [Assumption] 与 k3s；OpenShift（SCC）兼容为远期工作，不在 MS-01/MS-02 范围（用户 2026-10-10 裁决 OQ-023）。 | C-003 | P0（标准 K8s）P3（OpenShift，未排期） | 推导 + 用户（OQ-023） | IT |
| NFR-PORT-005 | 浏览器支持：最近两个主版本的 Chrome/Edge/Firefox/Safari。 | 控制台 | P0 | 假设 | MT |
