# 非功能需求

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 非功能需求 |
| 状态 | Stable |
| 版本 | 0.7.2 |
| 最后更新 | 2026-10-31 |
| 上游依赖 | [system-prd.md](system-prd.md), [../00-vision/goals.md](../00-vision/goals.md), [../00-vision/constraints.md](../00-vision/constraints.md) |

> 0.7.2 变更（所有者 2026-10-31 批准）：NFR-OPS-003 写明首个发布标签之后迁移必须保持 N-1 兼容，以及迁移 000006 的一次性例外；NFR-SEC-001、NFR-SEC-009 (2) 写明可信代理只采用 `auth.trustedProxyHeader` 声明的一族转发头（ADR-0021 补充 0.7.2），无需求变化。
> 0.7.1 变更（MS-00 收尾）：RPC 业务错误写作 `CODE/REASON`（ADR-0008 补充 0.7.1，所有者 2026-10-31 批准），无需求变化。
> 0.6.5 变更（处置 2026-10-18 三份 v0.6.4 复审，`reviews/review-dispositions-v0.6.4.md`）：NFR-AVL-003 措辞"保持 Supervisor 会话"（ARCH-110）。
> 0.6.3 变更（所有者 2026-10-17 裁决与 0.6.2 复审）：NFR-SEC-011 按"Agent 只有 namespace 内的权限"改写（ADR-0035，消除 0.6.2 的自相矛盾）；NFR-SEC-005/010 删除 Gateway 服务凭据与上游访问令牌、机密不进入任何持久化数据（REL-092）；NFR-AVL-002/008 增加 Gateway 经 Agent 中继的降级行为；NFR-OPS-004 (4) 对账前拒绝新建/启动/恢复（ADR-0036）；NFR-SCA-006 注明多 Shard 功能在 MS-02、规模验证在 MS-03；NFR-PERF-004 含快照进行中的测量。
> 0.6.1 变更（所有者裁决 10~12）：NFR-AVL-002/008、NFR-SEC-001/005、NFR-PERF-004 删除 tunnel 模式相关内容（ADR-0031）；NFR-OPS-004 (2) 采用档 A、档 B deferred（OQ-066 decided，ADR-0022 补充 0.6.1），(3)(4) 世代变更不自动作废会话，由管理员决定（ADR-0033）。
> 0.6.0 变更（2026-10-20 三份评审与所有者 2026-10-21 裁决 1/3/4/7/9）：NFR-SEC-001（Gateway → Supervisor 默认 TLS 并确认实例身份，Agent ↔ Supervisor 为 Shard CA 的 mTLS，OQ-033 关闭）、NFR-SEC-002（outbox 与事件中不含凭据）、NFR-SEC-004（工作空间 Pod 只放行 Supervisor 的两个端口、NetworkPolicy 生效自检、节点来源的残余风险）、NFR-SEC-005/010/011（删除实例身份 Secret 与工作空间 token、Agent 权限如实列出、etcd 加密声明）、NFR-PERF-004（Supervisor 一跳的预算）、NFR-AVL-002（tunnel 模式与 direct 一致、最长连接 24 h）、NFR-OPS-004（数据库世代与自动处置，ADR-0030）。
> 0.5.0 变更（所有者 issue #1/#2/#4/#5，2026-10-16）：NFR-SEC-001（Gateway 为 Envoy + 认证插件，direct 模式到主容器的传输，OQ-033 新默认）、NFR-SEC-004（主容器 PSS `baseline`、其余 `restricted`，ADR-0023）、NFR-SEC-010（工作空间机密按类型投递，取代"只在内存"，ADR-0024）、NFR-SEC-011（Agent 无集群级权限，ADR-0024）、NFR-AVL-002（Envoy 保留配置、已建立连接与最长时长，ADR-0026）、NFR-OPS-001（Gateway 随附 Envoy 镜像）、NFR-OPS-004（灾备档位、恢复模式与放行条件，ADR-0022，RPO/RTO 待 OQ-066）、NFR-PORT-002/004（离线清单、K8s 1.29+）、NFR-SCA-004、NFR-PERF-004 改写。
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
| NFR-SCA-004 | Gateway 单副本（Envoy + 认证插件，0.5.0）≥ 5,000 并发 WebSocket 连接、≥ 1 Gbps 转发吞吐；每个 Shard 的 Gateway 可通过增加副本线性扩展（无会话粘性要求）。 | IDE 流量 | P1 | 假设 | PT |
| NFR-SCA-005 | 数据库为唯一潜在单点扩展瓶颈；schema 设计所有热表以 `team_id` 为前导索引，为未来按 Team 分片预留。 | 远期 | P2 | 推导 | RV |
| NFR-SCA-006 | **每个 Shard 的 Agent 处理规模**（0.3.4，ADR-0018）：单个 Shard 内工作空间实例数 ≤ `runtime.maxInstancesPerShard`（默认 2,000 [Assumption]）时，Provider 观察到的实例状态变化从发生到上报控制面的延迟 P95 ≤ 5 s [Assumption]，切换或重连后的 Resync ≤ 30 s（与 NFR-AVL-003 一致）；达到上限的 Shard 不再被 Scheduler 选为新绑定，并告警。数值经 MS-03 压测校准（A-013）；多 Shard 的功能本身在 MS-02 交付（OQ-045 decided），本条只约束规模验证（0.6.3，PR-074）。 | 用户 2026-10-10 裁决 OQ-042：API Server 负载与对象过多拖慢事件处理 | P2 | 用户（驱动）+ 假设（数值） | PT |

## AVL 可用性与可靠性（Availability）

| ID | 描述 | 理由 | 优先级 | 来源 | 验证 |
|---|---|---|---|---|---|
| NFR-AVL-001 | 控制面月可用性目标 99.9%（按 API 成功率计）；依赖的数据库 HA 由部署方提供。 | 企业 SLA | P1 | 假设 | 监控（AC-NFR-AVL-001） |
| NFR-AVL-002 | **控制面降级**：控制面（API/DB）不可用时，已 `RUNNING` 的工作空间对已认证用户继续可访问 ≥ 15 分钟（认证插件以内存中的路由、JWKS 与撤销服务，Envoy 保留最后一次 xDS 配置，FR-NET-010）；已建立的连接保持，但受最长连接时长约束（默认 24 h 加抖动，FR-NET-015）；（0.6.1：tunnel 模式删除，Gateway 直连 Supervisor，ADR-0031）；Supervisor 的工作负载证书在本 Shard Agent 可达时续签，与控制面无关（ADR-0028）；0.6.3 起 Gateway 经本 Shard Agent leader 的中继连接控制面（ADR-0035）：控制面或 Agent leader 不可达时同样以缓存服务，Agent leader 切换（≤ 20 s）期间新的 PAT 换取失败、路由与撤销暂停更新，全部 Agent 不可达超过 `maxStaleness` 后该 Shard 的 Gateway 降级（FS-067）；新建/启动/停止不可用并返回明确错误；Gateway 上报的活动在恢复后补报，不导致工作空间被误停；Gateway 的访问审计写入认证插件的本地审计文件，控制面恢复后补传（ADR-0014）。 | UG-06 | P0 | 推导 | CT |
| NFR-AVL-003 | 某个 Shard 的活跃 Agent 与控制面断连 ≤ 10 分钟时：无状态丢失，Agent 保持与本 Shard 各 Supervisor 的会话（0.6.5 措辞更正，ARCH-110："中继"专指 `GatewayService` 中继），重连后 ≤ 30 s 内完成本 Shard 的全量对账；断连期间不向用户显示工作空间为失败，而是 `condition: AgentUnreachable`（0.3.4 取代 `ClusterUnreachable`）；同 Cluster 其他 Shard 的工作空间不受影响。 | C-006 | P0 | 推导 | CT |
| NFR-AVL-004 | 控制面组件支持滚动升级，升级期间 API 可用、运行中工作空间不受影响、进行中的状态转换在新实例上继续（协调器基于真相源重建状态）。 | 零停机 | P1 | 推导 | IT |
| NFR-AVL-005 | 任一控制面组件崩溃重启后 ≤ 60 s 恢复完整功能；进行中的工作空间转换具备幂等重试（at-least-once + 幂等 Provider 调用）。 | 自愈 | P0 | 推导 | CT |
| NFR-AVL-006 | 数据持久性：工作空间持久卷与快照在控制面任何故障下不丢失；平台不得在未确认快照上传成功前删除卷（归档原子性）。 | UG-02 | P0 | 推导 | AT, CT |
| NFR-AVL-007 | 协调器对每个工作空间的转换有超时（`PROVISIONING` 默认 10 min、`STOPPING` 默认 2 min [Assumption]），超时进入 `FAILED` 并清理，不允许无限期 `PENDING`。 | 无僵尸 | P0 | 推导 | AT |
| NFR-AVL-008 | **Shard 内 Agent 主备切换**（0.3.4，ADR-0018）：开启备用时，活跃 Agent 失效（进程崩溃、Pod 驱逐、失去本地 leadership）后，备用在 ≤ 本地 Lease 时长（默认 15 s [Assumption]）内成为 leader，并在其后 ≤ 30 s 内完成控制面租约获取与 Resync；切换期间任何时刻至多一个 Agent 服务（INV-RT-009）；运行中的工作空间不因切换被停止（切换宽限窗口内 Agent 与 Supervisor 的 `WatchStatus` 中断不计入 FS-005，0.5.0）；Agent 切换不中断已建立的 IDE 会话（0.6.1：tunnel 模式删除，Gateway 直连 Supervisor，ADR-0031）；切换期间 Gateway 的中继连接中断并在新 leader 就绪后自动重连，续传无重复、无丢失，审计补传的确认只来自 server（0.6.3，ADR-0035）；控制面滚动升级不触发 Agent 切换。 | 单执行者与可用性（Round 1 REL-004/005/006） | P1 | 推导 | CT |

## SEC 安全（Security）

| ID | 描述 | 理由 | 优先级 | 来源 | 验证 |
|---|---|---|---|---|---|
| NFR-SEC-001 | 所有组件间通信 TLS：Agent ↔ 控制面为 token + TLS（或 mTLS）；Agent ↔ Supervisor 为 Shard 工作负载 CA 签发的短期证书的 mTLS（0.6.0，ADR-0028）；**Gateway → Supervisor 工作空间入口为 TLS**，Gateway 以同一 CA 按请求校验对端证书的实例身份（0.6.0，ADR-0029；OQ-033 由此关闭；0.6.1 起只有直连一种方式，ADR-0031）；Supervisor → 主容器为 Pod 内 loopback 明文；对外仅 HTTPS：TLS 可在 Gateway（Envoy）终止，也可由上游 Ingress/负载均衡终止（FR-NET-007），无论哪种方式用户访问入口一律为 HTTPS，上游终止时 Gateway 只信任来自 `trustedProxies` 的 `X-Forwarded-*`，`Forwarded` 一律不用（0.7.2，ADR-0021 补充 0.7.2）。 | 基线 | P0 | 推导 + 所有者（裁决 1、7） | ST |
| NFR-SEC-002 | 所有机密（密码哈希、OAuth token、PAT 哈希、registry 凭据、secret env、agent token）在数据库中加密（信封加密，主密钥来自 `KeyProvider`：本地文件/KMS 插件）；PAT 与会话令牌只存哈希；任何领域事件、审计事件与 outbox 载荷都不含凭据明文（0.6.0，所有者裁决 3，INV-OBS-007），`pg_dump`、WAL 与 `outbox` 表的全文检索都检索不到测试注入的凭据值。KeyProvider 不可用时（0.3.6，REL-033）：进程启动 fail-closed（不变）；运行中进程使用内存中的已解密 DEK 缓存（`crypto.dekCacheTTL`，默认 1 h [Assumption]）与启动时解密的签名私钥继续服务；`/readyz`：已完成密钥加载的运行中进程只报告 KeyProvider 状态、不因此摘除自身；启动中尚未完成签名私钥与 DEK 加载的进程不就绪（fail-closed）。0.3.7 更正（REL-045）：Helm 为 server/controller/gateway 设 `maxUnavailable: 0`（`maxSurge ≥ 1`），新副本就绪前不终止旧副本，因此 KMS 中断期间的 `helm upgrade`、`helm rollback`、`kubectl rollout restart` 都只会使滚动停滞、不会减少可用副本；`idekube-platform admin preflight` 保留为可选的升级前只读检查，**不是**保证（`--no-hooks`、回滚与 rollout restart 都绕过它）。残余风险：崩溃、OOM、节点故障等非计划重启无法阻止；compose 与 `all-in-one` 单实例部署没有滚动重叠，重启即不可用（FS-047）。紧急覆盖：运维确需在 KMS 恢复前替换副本时，按 runbook 临时调大 `maxUnavailable` 或删除旧 Pod，代价是被替换的副本在 KMS 恢复前不可用。 | C-009 | P0 | 推导 + 用户（2026-10-15） | ST, RV, CT |
| NFR-SEC-003 | 授权**默认拒绝**；每个 API 端点声明所需权限；授权判定在 API 层统一执行且可审计；每次判定可解释其授予来源（基础角色 / 附加角色绑定 / 平台角色绑定、是否继承），记录于审计 `details.via` 并可经 `GetMyEffectiveRole`/`GetTeamEffectiveRole` 查询（FR-TEN-021，ADR-0017）；跨 Team 访问测试 100% 拒绝。 | G-005 | P0 | 推导 | AT, ST |
| NFR-SEC-004 | 工作空间隔离（0.5.0 改写，ADR-0023 决策 3；0.6.0 按 ADR-0029 修订）：工作空间主容器（idekube-container 镜像，入口以容器内 root 运行）符合 PSS `baseline`——禁止特权、能力集限于 baseline 允许集合（不含 `NET_RAW`、`SYS_ADMIN`、`MKNOD`）、`seccomp RuntimeDefault`、禁止 hostPath/hostNetwork/hostPID/hostIPC——集群支持时启用 user namespace（`hostUsers: false`，是否强制待 OQ-071；实例记录实际是否启用并有指标）；Supervisor sidecar 符合 PSS `restricted`，快照辅助实例为 `baseline` 中的最小能力集（`DAC_OVERRIDE`、`CHOWN`、`FOWNER`、`FSETID`，ADR-0024 补充 0.6.0 §2）；工作空间间网络默认拒绝；**工作空间 Pod 只接受本 Shard Gateway 到 Supervisor 入口端口 `22998`、本 Shard Agent 到 `22999` 与 `22998` 的入站，主容器的服务不对 Pod 外开放**（0.6.0）；Agent 周期探测 NetworkPolicy 是否生效，未生效的 Shard 不接受新放置并告警；来自节点或 hostNetwork Pod 的流量通常不受 NetworkPolicy 约束，是残余风险（安装文档要求 Shard 节点不运行不可信的 hostNetwork 工作负载；契约扩展 C12 落地后消除，OQ-080）；出站互联网可按 Team 限制。特权镜像变体（`featured/dind`、`featured/kathara` 等）当前不受支持（OQ-070）。 | C-010 | P0 | 推导 + 所有者（issue #1、裁决 7） | ST |
| NFR-SEC-005 | 令牌生命周期：access token ≤ 15 min，refresh 可撤销；工作空间访问 cookie 绑定 `workspaceId` 且 ≤ 24 h，带 `scope ∈ {full, team-ports}`（0.3.6，INV-IAM-007）；主容器与 Supervisor 持有的 容器访问令牌仅能作用于本实例，每次启动由 Agent 重新生成（0.6.3 起不再用于证明来自 Gateway，Gateway → Supervisor 为 mTLS，ADR-0035 决策 3）；Gateway 的证书由本 Shard CA 签发，默认 24 h、过半期续签（0.6.3）；Supervisor 的工作负载证书默认 24 h、过半期续签，私钥不离开 sidecar（0.6.0，ADR-0028；0.5.0 的实例身份证明 Secret 与工作空间 token 删除）；（0.6.1：隧道 token 随 tunnel 模式删除，ADR-0031）；数据库世代变更不自动作废会话，管理员可以 `admin recovery revoke-sessions` 让此前签发的会话与工作空间访问 token 一律失效（ADR-0033）；Agent 凭据按 Shard 签发（主备共享）且可轮换，轮换按 ADR-0018 补充 0.3.6 §8 的协议进行（新凭据经流下发、leader 条件更新 Secret、可立即吊销；0.3.7 更正：新凭据代在 leader 回执后才成为唯一可获取租约的凭据代，回执前新旧两代都可获取，REL-041）；（0.6.3：Gateway 服务凭据删除，ADR-0035）；`revoke-sessions` 在同一事务中撤销此前创建的会话，不依赖撤销条目的保留期（0.6.3，REL-100）。 | 最小权限 | P0 | 推导 | AT |
| NFR-SEC-006 | 供应链：发布镜像签名（cosign）、SBOM、CVE 扫描门禁；Supervisor 二进制校验和固定。 | 企业采购要求 | P1 | 推导 | RV |
| NFR-SEC-007 | 登录与令牌端点限流（如每 IP 10 次/分钟 [Assumption]）；本地账号登录失败 N 次锁定；所有拒绝记录审计。 | 暴力破解防护 | P1 | 推导 | ST |
| NFR-SEC-008 | 平台不记录用户工作空间内文件内容或终端输入；日志中不出现任何机密（自动脱敏）。 | 隐私 | P0 | 推导 | RV |
| NFR-SEC-009 | 控制台的 Web 安全基线：CSRF 防护（SameSite + 自定义头）、CSP、HSTS；控制台会话 cookie 永不发送到工作空间入口，工作空间访问 cookie 的 `Domain` 只限该工作空间的 host（subdomain 模式）。**这一承诺的前提**（0.3.8，REL-049，ADR-0021）：(1) 控制台主机不得等于任何非 `DECOMMISSIONED` Shard 的 `pathHost`，也不得等于任何非 `DECOMMISSIONED` Shard 的 `workspaceDomain` 或位于其下（`*.<workspaceDomain>`）；比较前把两侧主机名规范化（转小写、去掉末尾的点、IDN 转为 A-label、忽略端口；IP 字面量按地址比较，0.3.9，REL-058）；`CreateCluster`/`CreateShard`/`UpdateShardEntry` 拒绝这样的配置（`SHARD_HOST_CONFLICTS_CONSOLE`），server 与 Gateway 启动时以及 `admin preflight` 用同一实现校验，不满足即启动失败；(2) 控制台会话 cookie 为 host-only（不设 `Domain`）并带 `__Host-` 前缀、`Secure`、`Path=/`；server 只在 `auth.consoleUrl` 的主机上签发与接受会话 cookie，`all-in-one` 与 compose 的单一监听按请求主机精确分流控制台与 Gateway 流量，未知主机不落到控制台（0.3.9，REL-058）；请求主机默认只取 `Host`/`:authority`，只有来自可信代理来源（`auth.trustedProxies`）的连接才采用转发主机头（0.4.0，REL-072），且只采用 `auth.trustedProxyHeader` 声明的一族（`X-Forwarded-*` 或 `Forwarded`），另一族完全忽略（0.7.2，所有者 2026-10-31 批准，ADR-0021 补充 0.7.2）；(3) Gateway 转发到工作空间之前剥离平台 cookie（控制台会话 cookie 与工作空间访问 cookie）以及携带平台凭据的 `Authorization` 头（识别规则见 ADR-0021 补充 0.3.9）。控制台与工作空间同源时 (2)(3) 不提供隔离，(1) 是根本防线（0.3.9 更正，REL-058）。这只防止控制台会话被工作空间读取或携带，**不提供工作空间之间的浏览器隔离**：path 模式下所有工作空间同源，subdomain 模式下所有工作空间同站点，工作空间之间的隔离是 Gateway 的待设计要求（FR-NET-013，OQ-054 第 5 项；0.3.7 更正，REL-040）。 | Web 安全 | P0 | 推导 | ST |
| NFR-SEC-010 | **机密落地规则**（用户 2026-10-10 裁决"不随意保存 secret"；0.5.0 按所有者 issue #2 放宽为"按需经 Pod spec、K8s Secret 与文件提供"，ADR-0024 决策 5；0.6.0 按 ADR-0028 修订）：(1) **工作空间机密**（secret 环境变量、git/SCM 凭据、SSH host key 私钥、对象存储预签名 URL；0.6.3 起 容器访问令牌由 Agent 生成、不进入 DB）在 DB 中只以信封加密形式存在（NFR-SEC-002），**任何持久化的数据（含命令日志、`resolved_config`、日志）中不出现明文**（0.6.3，REL-092，INV-OBS-007）；投递到实例时按类型使用最窄的方式：只出现在实例作用域的 K8s Secret（`idk-ws-<instanceId>`，创建时即带指向 Pod 的 `ownerReferences`）中，经 `secretKeyRef` 环境变量或 tmpfs 文件只提供给需要它的容器（主容器或 Supervisor sidecar），预签名 URL 只在 Agent 与 Supervisor 之间的 mTLS 流中；Pod spec 中只出现引用与非机密值；**从不**写入 ConfigMap、镜像、持久卷与快照、日志、审计与事件（INV-OBS-007）；部署方须为 etcd 启用 Secret 静态加密并在配置中声明 `security.etcdEncryptionAttested`（A-017，自检无法确认时输出 Unknown 并告警）。(2) 镜像拉取凭据以 `kubernetes.io/dockerconfigjson` Secret `idk-pull-<instanceId>` 存在（不变）。(3) 平台组件自身凭据（DB DSN、KEK、Agent 服务凭据、Agent 注册令牌、插件令牌、Shard 工作负载 CA；0.6.3 删除 Gateway 服务凭据）由部署方以 K8s Secret 或 CI secret 提供，或由 Agent 生成后以 create-only 写入（`idk-agent-credential`、`idk-shard-ca`，只有 Agent 的 ServiceAccount 可读），配置以 `${env:}`/`${file:}` 引用，绝不提交到仓库、绝不进入工作空间。(4) DB 中的响应缓存（如幂等表）不得保存一次性明文。(5) Supervisor 的工作负载证书与私钥（0.6.0，ADR-0028）只在 sidecar 内存与 sidecar 专属 tmpfs 中，不进入任何 Secret、DB 或持久卷，不交付给主容器，不能访问任何平台或集群 API。 | C-009；用户裁决；所有者 issue #2 | P0 | 用户 + 所有者 + 推导 | ST, RV |
| NFR-SEC-011 | **Agent 权限限定在 Shard namespace 内**（0.3.4，ADR-0018；0.6.0 按 ADR-0028 决策 6 改写并如实表述 RBAC 的限制；0.6.3 按所有者 2026-10-17 裁决"Agent 只有 namespace 内的权限"改写，ADR-0035 决策 6，取代 0.6.2 的"允许授予必要的集群级权限"）：Agent 的权限只在其 Shard 作用域内授予（K8s：Role/RoleBinding）：pods 与 `pods/log`、persistentvolumeclaims、networkpolicies、jobs、events 只读、leases；secrets 只有 `create`/`delete`（K8s RBAC 不能以名称前缀限定这两个动词，因此对象范围依赖 Shard namespace 由平台独占，NFR-ISO-003）与对 `idk-agent-credential`、`idk-shard-ca` 两个固定名字的 `get`/`update`，**不授予 Secret 的 list/watch**；configmaps 只用于钩子与 CA bundle；Agent 不创建、不修改作用域对象本身（K8s 不创建 namespace）；**Agent 没有任何集群级权限**（不生成任何 ClusterRole/ClusterRoleBinding；可选的只读 nodes 删除；投射 token 的离线校验所需的 JWKS 由集群默认的 issuer discovery 绑定覆盖），明确禁止 `pods/exec`、`pods/attach`、`nodes/proxy`、`impersonate`、RBAC 写、CSR、`tokenreviews`、`serviceaccounts/token`；Agent 对 Gateway 的"操控"限于配置（中继）与身份（Shard CA 签发证书），不包括 Gateway 的部署；签发职能在不持有 Agent 凭据与 K8s 凭据的独立容器中（ADR-0035 决策 6）；安装文档给出完整权限清单，`kubectl auth can-i --list`（Shard namespace 与全部 namespace）结果与清单一致。 | 最小权限；OQ-042/043/044；所有者裁决 1 与 2026-10-17 裁决 | P0 | 推导 + 所有者 | ST |

## OBS 可观测性（Observability）

| ID | 描述 | 理由 | 优先级 | 来源 | 验证 |
|---|---|---|---|---|---|
| NFR-OBS-001 | 每个组件 100% 暴露 Prometheus 指标（FR-OBS-002）；关键 SLI（API 成功率/延迟、工作空间启动成功率/时长、Gateway 错误率、Agent 连接状态）有预置 Grafana 仪表盘与告警规则样例。 | 运维 | P0 | 推导 | RV |
| NFR-OBS-002 | 任一用户可见的错误都能通过 `requestId` 在日志中定位到完整链路；日志保留由部署方决定。 | 排障 | P0 | 推导 | MT |
| NFR-OBS-003 | 审计事件完整性：所有写 API 100% 产生审计事件；每个审计事件在操作对外生效前已持久写入其强制审计层（DB 写路径：同一数据库事务的 outbox；Gateway 访问：本地审计文件），强制审计层写失败则操作失败（fail-closed，用户确认 OQ-019）；L0 → L1、L1 → 外部 Sink 均为 at-least-once，以事件 `id` 去重（ADR-0014）。 | C-008 | P0 | 用户 + 推导 | AT, CT |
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
| NFR-PERF-004 | Gateway 引入的额外延迟（含 `ext_authz` 判定、Gateway → Supervisor 的 mTLS 与 Supervisor 的 loopback 转发，0.6.0/0.6.3；含 RUNNING 快照进行中的测量，REL-098）P95 ≤ 10 ms（0.6.1：tunnel 模式及其 ≤ 30 ms 的目标删除，ADR-0031）；Supervisor 一跳相对 0.5.0 直达的额外延迟 P95 ≤ 5 ms、WebSocket 吞吐下降 ≤ 10% [Assumption：验证方式为 AC-NFR-PERF-004 的对比测量，ADR-0029 决策 7]。 | IDE 手感 | P1 | 假设 | PT |
| NFR-PERF-005 | `stop` 请求至 `STOPPED` ≤ 45 s（含 30 s 优雅期）；`RUNNING` 时 1 GiB 持久目录快照 ≤ 2 min。 | UX | P1 | 假设 | PT |
| NFR-PERF-006 | 归档恢复 1 GiB ≤ 2 min（S3 同区域）。 | UX | P1 | 假设 | PT |

## OPS 可运维性（Operability）

| ID | 描述 | 理由 | 优先级 | 来源 | 验证 |
|---|---|---|---|---|---|
| NFR-OPS-001 | 官方分发：Helm Chart（控制面；Gateway 由 Envoy 与认证插件两个容器组成，Envoy 使用固定版本的上游镜像，0.5.0）、Helm Chart（Runtime Agent）、Docker Compose（单机，随附 Envoy）、单二进制（控制面；Gateway 另需 Envoy）；`make dev-up` 在 kind/k3d 上 ≤ 10 min 起全栈（G-009）。安装文档（0.4.0，用户裁决 3）写明：平台不要求独占 PostgreSQL 实例，但提交水位是实例级的，同一实例上其他数据库或会话中长时间运行的写事务会推迟平台事件（审计外发、通知、用量、路由与状态推送）的可见时间（不丢失；撤销不受影响）；平台连接的会话超时（`db.session.*`）与 `admin preflight` 的相关检查见 db spec §4.5。 | G-009, C-005 | P0（Helm + 二进制）P1（Compose） | 推导 | IT |
| NFR-OPS-002 | 配置有 JSON Schema，`idekube-platform config validate` 可离线校验（平台侧运维子命令，ADR-0019）；错误信息包含路径与修复建议。 | 可运维 | P0 | 推导 | AT |
| NFR-OPS-003 | 数据库迁移版本化、幂等、可前向；提供平台侧运维子命令 `idekube-platform migrate status`/`migrate up`（ADR-0019，FR-ADM-008）。（0.7.2）自首个发布标签起，每个迁移都必须与上一版本的二进制兼容（N-1：旧二进制在新 schema 上照常服务，改主键、约束或列语义须按"先扩展、后收缩"分版本进行）；唯一例外是迁移 000006（`idempotency_keys` 主键改为 `(principal_id, key)`）——它之前构建的二进制的 `ON CONFLICT (key)` 在新 schema 上失败，不满足 N-1，因 000004 与 000006 都在首个发布标签之前（同在 MS-00）而被接受。 | 升级 | P0 | 推导 | AT |
| NFR-OPS-004 | **备份、灾备与恢复**（0.5.0 改写，所有者 issue #5，ADR-0022；0.6.0 按所有者裁决 4 改写，ADR-0030）：(1) 备份 = PostgreSQL 的 PITR（连续 WAL 归档 + 周期基础备份）+ 单独保存的 KEK/KeyProvider 材料；对象存储不随 DB 回退（建议开启版本化）；也支持逻辑备份（`pg_dump`）恢复到新的数据库，RPO 等于 dump 间隔；`admin preflight` 检查 WAL 归档配置与数据库身份函数的可执行性。(2) **目标档位：档 A**（0.6.1，所有者裁决 12，ADR-0022 补充 0.6.1，OQ-066 decided）：定期基础备份（默认每日）+ 连续 WAL 归档（`archive_timeout` ≤ 300 s）的 PITR，RPO ≤ 5 min，RTO ≤ 4 h（从开始恢复数据库到平台恢复服务，含 PITR 回放、世代变更与各 Shard 首次对账，不含人工复核）[Assumption：RTO 的前提为基础备份恢复加一天 WAL 回放 ≤ 3 h，以 AC-NFR-OPS-004 的演练验证]；数据库由部署方运行，数值是按安装文档配置时的目标，平台的恢复演练按它验收；`admin preflight` 检查档 A 的配置。同步备库（档 B）deferred，不在任何里程碑内；平台不要求、不检测、不依赖同步复制。(3) **数据库回退后的数据正确性不依赖人工步骤**：数据库身份变化或强证据自动触发世代变更（FR-ADM-009）：读取方回退到全量快照、基于时间的删除顺延、删除在各 Shard 与 Store 对账后自动恢复；**不自动作废会话与 token**——是否让所有人重新登录由管理员以 `admin recovery revoke-sessions` 决定（0.6.1，所有者裁决 13，ADR-0033）；运维只在回退到旧状态或原地恢复时显式声明。(4) **恢复期间的可用性**（取代 0.5.0 的"已运行的工作空间不受影响"的笼统表述）：已建立的连接不中断，进程与数据不受影响；用户不需要重新登录（管理员执行 `revoke-sessions` 时除外）；**对账完成前拒绝该 Shard 上的新建、启动与恢复**（`UNAVAILABLE/SHARD_RECONCILING`，通常为分钟级；0.6.3，OQ-067 decided，ADR-0036），对账包含停止恢复点之后启动、仍在运行的无记录实例（数据保留在卷上），以免同一卷被两个实例挂载；带 `RecoveryReviewRequired` 的工作空间待管理员处置；不需要重新部署任何 Gateway 或 Agent。(5) Shard 租约的 epoch 在恢复后仍单调（INV-RT-012）；无任何自动删除作用于无 DB 记录的对象（INV-STO-006/007）。(6) 恢复点之后的审计事件可能丢失（所有者 2026-10-21 裁决 4 接受）。 | 灾备 | P1（P0：身份检测、世代变更与按范围暂停，随 FR-ADM-009） | 推导 + 用户（2026-10-15）+ 所有者（issue #5、裁决 4） | MT, CT（AC-NFR-OPS-004） |
| NFR-OPS-005 | 版本兼容：控制面 vN 兼容 Agent vN-1（协议版本协商）；Supervisor 不与控制面通信（FR-IAM-012），它的兼容窗口只在 Agent 与 Supervisor 之间：Agent vN 能连接并操作 Supervisor vN 与 vN-1（0.5.0 起由 Agent 主动连接，ADR-0024）（0.3.8 更正，ARCH-059 (10)）（0.3.6，ARCH-022：supervisor 镜像默认跟随 Agent 发布版本），超出窗口时 Agent 不对其执行操作（`INCOMPATIBLE_SUPERVISOR`），运行中的旧 Supervisor 加 condition `SupervisorOutdated` 而不被强制停止；不兼容时 Agent 明确拒绝并上报。 | 滚动升级 | P1 | 推导 + 用户（2026-10-15） | IT |
| NFR-OPS-006 | 控制面重启后不需要人工干预即可恢复所有进行中的工作空间转换（基于数据库中的期望状态与 Runtime 的实际状态对账）。 | 自愈 | P0 | 推导 | CT |
| NFR-OPS-007 | 所有后台任务（GC、归档、对账、审计投递）有可配置周期、可手动触发、有执行指标与最近一次结果。 | 可见性 | P1 | 推导 | AT |

## PORT 可移植性（Portability）

| ID | 描述 | 理由 | 优先级 | 来源 | 验证 |
|---|---|---|---|---|---|
| NFR-PORT-001 | 核心代码不依赖任何云厂商 SDK；云特定能力（KMS、DNS、对象存储优化）均通过插件。 | C-003 | P0 | 推导 | RV |
| NFR-PORT-002 | 气隙部署：所有镜像（平台的 3 个镜像、固定版本的 Envoy 镜像与模板引用的 idekube-container 镜像，0.5.0）可镜像到内网 registry；无运行时外网调用（禁止遥测上报默认开启）；文档提供离线安装清单。 | G-011 | P1 | 推导 | MT |
| NFR-PORT-003 | 控制面与 Agent/Supervisor 提供 `linux/amd64` 与 `linux/arm64` 构建。 | 异构硬件 | P1 | 推导 | AT |
| NFR-PORT-004 | Kubernetes Provider 支持 K8s 1.29–当前最新 [Assumption，A-016：原生 sidecar] 与 k3s；OpenShift（SCC）兼容为远期工作，不在 MS-01/MS-02 范围（用户 2026-10-10 裁决 OQ-023）。 | C-003 | P0（标准 K8s）P3（OpenShift，未排期） | 推导 + 用户（OQ-023） | IT |
| NFR-PORT-005 | 浏览器支持：最近两个主版本的 Chrome/Edge/Firefox/Safari。 | 控制台 | P0 | 假设 | MT |
