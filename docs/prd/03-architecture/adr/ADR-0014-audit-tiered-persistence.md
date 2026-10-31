# ADR-0014：审计分层持久化与 fail-closed（本地审计文件 + 事务 outbox + 外部 Sink）

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed；0.3.6 补充：本地审计文件总量上限与滚动、平台侧运维子命令写 L0；0.3.9 补充：`audit_outbox` 即 db outbox 中的审计行，以提交水位游标消费；0.5.0 补充：Gateway 的本地审计文件由认证插件进程写入（[ADR-0026](ADR-0026-gateway-envoy-and-authn-plugin.md)），强制层语义不变；**0.6.0 补充**：本地审计文件不再是数据库恢复的输入（[ADR-0030](ADR-0030-database-generation-and-automatic-recovery.md) 取代 ADR-0022 的收紧事件重放），见文末；**0.7.1 补充**（所有者 2026-10-31 批准）：决策 6 与补充 0.3.6 第 2 条中的 hostPath 选项删除（默认 `emptyDir`，可选 PVC）；`audit_events` 主键为 `(id, time)`、只追加由触发器保证、迁移为 `audit.dispatcher` 种入零位置游标 |
| 日期 | 2026-10-10 |
| 关联需求 | C-008, G-008, FR-OBS-001, FR-OBS-009, FR-NET-004, NFR-OBS-003, NFR-AVL-002, NFR-SCA-001, INV-OBS-001, INV-OBS-002, INV-OBS-005 |
| 扩展 | [ADR-0004](ADR-0004-stateless-control-plane-and-state-store.md) 决策第 2 条（事务 outbox）：outbox 仍是 DB 写路径的强制审计层，本 ADR 在其前后增加本地层与外部层 |
| 上游 | 用户 2026-10-10 对 OQ-019 的裁决：确认 fail-closed（"✅"），并要求"需要配合多种审计日志源，低级审计日志源包括本地audit文件，几乎不可能失败" |

## 背景

0.2.0 的审计管道是：写事务内插入 `audit_outbox` → Dispatcher（controller leader）写入 `audit_events` 并投递到外部 Sink；outbox 写失败时业务事务失败（fail-closed，当时为假设）。用户确认 fail-closed，并要求多种审计日志源，其中最底层是几乎不可能失败的本地审计文件。现有设计还有三个缺口：(1) Gateway 不访问 DB，其访问审计"经 server 入 outbox"，控制面不可用时（NFR-AVL-002 降级期）无处可写——要么丢失，要么只能拒绝访问；(2) 企业常用节点日志代理采集本地审计文件送往 SIEM，现有设计没有这样的日志源；(3) DB 从备份恢复时，备份点之后的审计记录随之丢失。

## 决策驱动因素

1. C-008：审计追加写、可导出、带时间与操作者；OQ-019：审计写不进强制层则操作不得生效。
2. fail-closed 的可用性代价必须很小：强制层应是"几乎不可能失败"的本地操作或与业务同生共死的 DB 事务。
3. NFR-AVL-002：控制面不可用期间 Gateway 仍要放行已认证用户，同时不能丢审计。
4. 最小依赖（ADR-0004）：不把外部日志系统变成必需依赖。
5. 可去重：同一事件可能经多条路径到达同一层，必须可去重。

## 备选方案

| 方案 | 评估 |
|---|---|
| X1 只有事务 outbox（0.2.0 现状） | Gateway 审计在控制面不可用时无处落地；没有本地日志源；DB 回滚即丢审计 |
| X2 以外部 Sink（syslog/Kafka）作为同步强制层 | 可用性被外部系统绑定；违反最小依赖；fail-closed 代价过高 |
| X3（选定）三层：L0 本地审计文件（每个控制面进程同步追加）+ L1 DB（同事务 outbox → `audit_events`）+ L2 外部 Sink（异步 at-least-once）；按生产者类型确定强制层 | 满足裁决；强制层或为本地追加写、或为业务同一事务；Gateway 降级期审计不丢 |
| X4 只有本地文件，由外部采集器汇聚（类似 K8s apiserver 审计日志） | 失去可查询的审计存储与与业务事务的绑定，审计查询 API（FR-OBS-006）需依赖外部系统；否决 |

## 决策

1. **分层**：
   - **L0 本地审计文件**（`file` sink，恒开、不可禁用）：server、controller、gateway 的每个进程把自身产生的每条审计事件以 JSONL 追加写入本地目录 `observability.audit.localFile.dir`；组提交 fsync（窗口默认 10 ms [Assumption]）；文件权限 0600、目录 0700；按大小（默认 100 MiB [Assumption]）或时间轮转，按 `retention`（默认 7 天 [Assumption]）清理；平台写入后从不改写。该目录同时是企业日志采集器可直接采集的审计日志源。
   - **L1 数据库**（`database` sink）：`audit_outbox`（与业务写同事务）→ Dispatcher → `audit_events`（追加表，INV-OBS-002）。审计查询与导出的权威来源。
   - **L2 外部 Sink**（`audit.sink.v1` 插件：stdout、webhook、s3、P1 syslog/kafka）：Dispatcher 从 L1 异步 at-least-once 投递，各 Sink 独立游标（不变）。
2. **事件标识**：审计事件 `id` 为生产者生成的 ULID；L1 以 `id` 为主键去重（`ON CONFLICT (id) DO NOTHING`）；L2 消费者可据 `id` 去重。
3. **强制层与 fail-closed**：
   - DB 写路径（server/controller 的 RPC 与控制器动作）：强制层 = L1 outbox（同事务）；outbox 写失败 → 整个事务失败、请求失败（不变）。事务提交后再追加 L0（冗余副本）；L0 追加失败不回滚已提交事务，计 `idekube_observability_audit_local_write_failures_total` 并告警，连续失败达到阈值（默认 3 次 [Assumption]）时该进程 `/readyz` 失败，由负载均衡摘除。
   - Gateway 访问：强制层 = L0；访问授予在转发前先追加 L0，失败即拒绝（503 `AUDIT_UNAVAILABLE`）（INV-OBS-005）。已建立的连接不因后续 L0 故障被中断（其授予已审计）。
   - 拒绝事件同样写入强制层；为防止未认证请求洪泛写满磁盘，Gateway 对拒绝事件按（来源 IP、workspaceId、原因）在去重窗口内聚合计数后写一条。
4. **Gateway 访问审计单位**：新 WebSocket 连接、新 SSH 会话、新 CLI 隧道各记一条；普通 HTTP 请求按（userId、workspaceId、port）在 `accessAuditWindow`（默认 5 min [Assumption]）内首个请求记一条。
5. **Gateway 补传**：Gateway 把 L0 中的事件经 `GatewayService.ReportAuditEvents`（批量、按 Shard 凭据鉴权，INV-IAM-006）补传到 server，server 写入 L1；收到确认后 Gateway 把游标（文件、偏移）落盘；控制面不可用时事件在 L0 累积，恢复后按序补传。尚未补传的文件不被保留策略清理；磁盘使用率达到告警阈值（默认 80% [Assumption]）时告警，写满则 fail-closed。
6. **卷**：L0 目录默认使用 `emptyDir`（容器重启不丢，Pod 删除丢）[Assumption，OQ-031]；Helm 提供 PVC / hostPath 选项；Gateway 优雅退出时在 `drainTimeout` 内尽力完成补传。
7. **不变的部分**：审计事件 schema、`audit_events` 追加写与 DB 权限、Dispatcher 单实例与各 Sink 游标、外部 Sink 插件接口均不变。

## 后果

- 正面：控制面不可用期间 Gateway 审计不丢且不需要拒绝访问；fail-closed 的强制层要么是本地追加写，要么与业务同一事务，可用性代价可忽略；企业可直接采集本地审计文件；DB 从旧备份恢复时，各进程的 L0 文件保留了备份点之后的审计副本。
- 负面：Gateway 不再是纯无状态（持有本地审计缓冲与游标）；需要磁盘容量规划与监控；审计存储有冗余（L0 与 L1）；默认 `emptyDir` 下"控制面不可用期间 Gateway Pod 被删除"会丢失未补传事件（残余风险，OQ-031）。
- 安全：L0 只防止平台自身改写，不防止主机管理员篡改；需要防篡改的部署应把 L0 实时采集到外部 WORM/SIEM（L2 或日志代理）。
- 需同步的工件：C-008 推论、FR-OBS-001/009、NFR-OBS-003、NFR-SCA-001、NFR-AVL-002、INV-OBS-005、observability 与 gateway spec/interfaces、data-flow §7、AC-OBS-001/009、FS-013/018/030、T-BASE-06、T-NET-12。

## 补充（0.3.6）：本地审计文件的总量上限、平台侧运维子命令的审计

上游：用户 2026-10-10 对 OQ-019 的补充批注（"本地审计文件必须要有大小限制，滚动更新（会用 filebeat 等工具收集，算到 future work 里）"），2026-10-15 经主会话确认采纳；OQ-031 批注"✅"（确认默认 `emptyDir`）；用户 2026-10-15 对 PR-022 的裁决（平台侧运维子命令必须写 L0）。

1. **总量上限与滚动**（补充决策 1、决策 5）：每个进程的本地审计目录有硬性上限 `observability.audit.localFile.maxTotalSize`（默认 2 GiB [Assumption，A-012]），单文件按 `maxFileSize` 轮转。达到上限时：
   - server/controller：删除最旧的文件。这些文件中的事件都是在 L1 提交之后才写入 L0 的冗余副本，删除不影响 L1 的完整性。
   - gateway：只删除**已补传**的最旧文件；若未补传的数据本身已达到上限，则不删除任何未补传数据，新访问按 fail-closed 拒绝（503 `AUDIT_UNAVAILABLE`，FS-030）。审计不可丢弃的约定不变。达到上限的 80% 时告警。
   - 决策 5 中"尚未补传的文件不被保留策略清理"保持；它与总量上限的关系以本条为准。
2. **卷类型**：默认 `emptyDir`，Helm 提供 PVC/hostPath 选项（OQ-031 经用户确认，decided）。
3. **采集工具集成为远期工作**：本地审计文件已是可被节点日志代理采集的审计日志源；官方提供 filebeat 等采集器的配置与集成列为远期（未排期），见 milestones"远期"。
4. **平台侧运维子命令**（FR-ADM-008）：会改变平台状态的平台侧运维子命令（`idekube-platform migrate up`、`idekube-platform admin keys rotate`）在生效前把审计事件同步写入 L0（使用该命令所加载配置中的本地审计目录），写失败则不执行（fail-closed）；DB 可用时同时写入 L1。事件 actor 为 `OPERATOR`，`id` 为 `<OS 用户>@<主机名>`。只读命令（`config validate`、`migrate status`、`admin preflight`）不要求审计。

## 补充（0.3.9）：L1 outbox 的表名与消费方式

上游：ARCH-065（`reviews/2026-10-18-architecture-v0.3.8.md`）。本补充只追加。决策中的 `audit_outbox` 指 `internal/core/db` 所有的单一 `outbox` 表中 `category = AUDIT` 的行（ADR-0004 补充 0.3.9）；Dispatcher 与各外部 Sink 是该表的提交水位游标消费者（`audit.dispatcher`、`audit.sink.<name>`），不再以 `FOR UPDATE SKIP LOCKED` 认领 outbox 行。强制层、fail-closed 与以事件 `id` 去重的语义不变。

## 补充（0.5.0）：Gateway 的本地审计文件由认证插件进程写入

上游：所有者 issue #4、#7（2026-10-16），[ADR-0026](ADR-0026-gateway-envoy-and-authn-plugin.md)。本补充只追加。

- Gateway 改为 Envoy + 认证插件之后，访问审计在插件的 `ext_authz` 判定中、放行之前同步写入插件进程的本地审计文件；写失败即拒绝（503 `AUDIT_UNAVAILABLE`），强制审计层语义与补传、总量上限规则不变（INV-OBS-005）。Envoy 输出的是运维访问日志（FR-NET-012），不是审计。
- 术语"本地审计文件"与"强制审计层"经所有者确认保留（issue #7）。
- 本地审计文件同时是数据库恢复时收紧事件重放的来源之一（[ADR-0022](ADR-0022-no-crd-and-database-disaster-recovery.md) 决策 6 R2(c)）：server/controller 的 L0 是 DB 写路径审计事件的冗余副本，保留期建议覆盖最近一次可用备份之后的窗口。

## 补充（0.6.0）：本地审计文件不再作为恢复输入

- 0.5.0 补充中"L0 作为恢复时收紧事件重放的来源"（ADR-0022 决策 6 R2(c)）随 ADR-0030 取消：数据库回退后的安全状态由短期凭据失效、撤销回灌与目录同步保证，不读取本地审计文件或外部 Sink。L0 的强制审计层语义、总量上限与补传不变；OQ-031 的默认（`emptyDir`）不再与恢复能力冲突（REL-075 (a)）。
- 数据库回退造成的审计事件丢失由所有者 2026-10-21 裁决 4 接受（"审计事件被删除，可以接受"），记为已接受风险（ADR-0030 决策 11）。

## 补充（0.7.1）：本地审计卷删除 hostPath；`audit_events` 的主键与只追加的强制方式

上游：所有者 2026-10-31 裁决（变更请求 A4、B4，MS-00 实现中发现）。本补充只追加，两条均为所有者批准的内容。

1. **卷类型**（取代决策 6 与补充 0.3.6 第 2 条中的"Helm 提供 PVC / hostPath 选项"，OQ-031 修订）：本地审计文件的卷默认 `emptyDir`，Helm 提供 PVC 选项，**不提供 hostPath**。理由：Pod Security Standards 自 `baseline` 级起禁止 hostPath，控制面 chart 按 `restricted` 编写；需要节点本地盘时用 PVC 配合 `local` StorageClass，Pod 中无需 hostPath。默认 `emptyDir` 下"控制面不可用期间 Gateway Pod 被删除会丢失未补传事件"的残余风险不变，写入运维手册（T-OPS-01）。
2. **`audit_events` 的主键与去重**（更正决策 2 中"L1 以 `id` 为主键去重（`ON CONFLICT (id) DO NOTHING`）"）：表按 UTC 月分区，PostgreSQL 要求分区表的主键包含分区键，因此主键为 `(id, time)`。去重不受影响：事件的 `time` 在产生时与 `id` 一起固定，同一事件的每个副本（含 Gateway 补传）都带相同的 `(id, time)`，写入为 `ON CONFLICT (id, time) DO NOTHING`。
3. **只追加的强制方式**（INV-OBS-002）：表的属主不受 `REVOKE` 约束，因此不以权限作为保证，而以触发器保证——分区父表上的行级 `BEFORE UPDATE OR DELETE` 触发器（自动克隆到每个现有与将来的分区）；父表与每个分区各一个 `BEFORE TRUNCATE` 语句触发器（语句触发器不克隆，分区上的由建分区函数 `idk_audit_events_ensure_partitions` 在创建分区时添加）。保留期清理按分区整体删除，不受触发器影响。
4. **Dispatcher 的初始游标**：迁移 000005 同时为 `audit.dispatcher` 写入零位置的游标行，dispatcher 首次注册之前写入 outbox 的审计事件因此不会被跳过（db spec §4.4 的"从注册时的水位开始"对它不适用）。

需同步的工件：observability spec §4/§7/§13、gateway spec §8、db spec §4.3/§4.4、INV-OBS-002、data-flow §7、FS §F、T-OPS-01、README §5（OQ-031 行）。
