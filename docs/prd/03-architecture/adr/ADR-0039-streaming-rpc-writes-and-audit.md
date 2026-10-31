# ADR-0039：流式方法中写操作的事务与审计模型（发起审计的读流、逐消息事务的会话流）

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-31 批准，0.7.3；OQ-100 decided，名称照用，见文末补充 0.7.3）；原 proposed（0.7.2 新增，登记为 OQ-100；须在 MS-01 的 T-RT-03（Agent 连接）与审计导出任务开始前由所有者裁决） |
| 日期 | 2026-10-31 |
| 关联需求 | FR-OBS-001, FR-OBS-006, FR-RT-013, INV-OBS-001, INV-IAM-006, NFR-OBS-003 |
| 相关 | [ADR-0004](ADR-0004-stateless-control-plane-and-state-store.md)（"一个 RPC 一个事务"与补充 0.4.0 第 4 条的明文例外）；[ADR-0008](ADR-0008-api-style.md)（决策 6 幂等、补充 0.7.1/0.7.2）；[ADR-0014](ADR-0014-audit-tiered-persistence.md)（强制审计层）；[ADR-0017](ADR-0017-authorization-model-v2.md)（补充 0.4.0 的授权声明、补充 0.7.2 的声明式 subject）；[ADR-0038](ADR-0038-batch-rpc-middleware.md)（批量 RPC，同属"中间件持有的多事务单元"） |
| 上游 | 所有者 2026-10-31 批准的 MS-00 审查修复（修复任务 F2 已实现"注册时拒绝未声明 `NO_SIDE_EFFECTS` 的流式方法"）与编排者 2026-10-31 指出的冲突 |

## 背景

MS-00 的写 RPC 模型是"一个写 RPC 一个事务，事务由中间件持有"：认证、授权、幂等、在同一事务中写审计事件（outbox，强制审计层）、提交后镜像到 L0（ADR-0038 背景）。只有未声明 `idempotency_level = NO_SIDE_EFFECTS` 的**一元**方法在这个事务中执行并被审计；流式方法既没有事务也没有审计。所有者批准的修复因此规定：在流式写操作有设计之前，注册时拒绝任何未声明 `NO_SIDE_EFFECTS` 的流式方法（客户端流、服务端流、双向流），修复任务 F2 已实现。

基线中有三个由 `internal/apiserver` 注册、却不能声明 `NO_SIDE_EFFECTS` 的流式方法：

| 方法 | 形态 | 副作用 |
|---|---|---|
| `RuntimeAgentService.Connect`（runtime interfaces §2，principal `AGENT`） | 双向流，长期（小时级），MS-01 关键路径 | 首条 `Hello` 获取 Shard 租约（写 `shard_leases`，epoch 递增）；此后的实例、卷、快照事件、心跳、`Resync`、命令回执与 Supervisor 汇报更新观察状态与容量，写领域事件 |
| `ExportTeamAuditEvents`、`ExportPlatformAuditEvents`（observability interfaces §1） | 服务端流 | 数据只读，但导出本身要审计（`audit.export`：谁在何时导出了哪个范围） |

其余流式方法（`WatchRoutes`、`WatchRevocations`、`WatchWorkspace(s)`、`GetWorkspaceLogs`、`ExportTeamUsage`）只读，声明 `NO_SIDE_EFFECTS` 即可注册。插件接口（`idekube.plugin.*`）与 Agent ↔ Supervisor 协议不经 `internal/apiserver`，不在本 ADR 范围内。

## 决策驱动因素

1. 流式方法的写操作与一元写方法有同样的强制保证：处理器无法绕过授权、subject 作用域、事务边界与审计（INV-OBS-001、INV-IAM-006）。
2. 不引入长事务：一条 Agent 流存活数小时，一个流级事务会压住提交水位并触发会话超时（ADR-0004 补充 0.4.0）。
3. 审计记录"谁做了什么"，不记录凭据持有者对其作用域内状态的观察；观察引起的状态变化以领域事件记录。
4. 中间件在注册时静态识别流式方法的写模式，与识别读方法（`NO_SIDE_EFFECTS`）与批量方法（ADR-0038 的 `(idekube.batch)`）的方式一致。
5. 机制最少，并与 ADR-0038 共用"中间件持有的单元事务"。

## 备选方案

| 方案 | 说明 | 评估 |
|---|---|---|
| A 方法选项声明流的写模式，中间件持有每个单元的事务与审计（**建议**） | 两种模式：发起审计的读流（开始前一条审计）与逐消息事务的会话流（每条入站消息一个短事务，会话开始与结束各一条审计，需要审计的消息类型逐个声明） | 满足驱动 1~5；新增一个方法选项、一个字段选项与流包装 |
| B 每条业务消息一个短事务并各写一条审计 | 不区分观察与指令 | 心跳与观察事件每 Shard 每秒可达数十条，审计被观察淹没，违反驱动 3；`audit_events` 的容量与外部 Sink 的成本随之上升 |
| C 导出改为两步：一元 `BeginAuditExport` 写审计并返回句柄，流式读取声明 `NO_SIDE_EFFECTS` | 只解决导出 | 改变对外 API（两次调用、句柄的有效期与绑定），而方案 A 的"开始前审计"对客户端无感；Agent 流仍无解 |
| D Agent 流不经 `internal/apiserver`，由 runtime 自建 gRPC 服务与鉴权 | 绕开中间件 | 授权、subject 作用域与审计在两处实现，违反驱动 1 |
| E 处理器自行开事务、自行写审计，中间件只认证与授权 | 现状的延伸 | 遗漏只能靠评审发现，与 ADR-0038 方案 B 被否决的理由相同 |

## 决策（0.7.2 proposed；0.7.3 accepted）

1. **识别**：在 `proto/idekube/annotations.proto` 新增方法选项 `StreamSpec stream = 51107;`：
   ```protobuf
   message StreamSpec {
     StreamWrites writes = 1;
     string session_audit_action = 2;   // 仅 PER_MESSAGE：会话审计动作的前缀，如 "runtime.agent.session"
   }
   enum StreamWrites { STREAM_WRITES_UNSPECIFIED = 0; AUDITED_READ = 1; PER_MESSAGE = 2; }
   ```
   以及字段选项 `string message_audit_action = 51108;`（只用于 `PER_MESSAGE` 方法的客户端消息中 `oneof` 的成员）。名称（`(idekube.stream)`、`AUDITED_READ`、`PER_MESSAGE`、`(idekube.message_audit_action)`）待所有者批准；取值名与包 `idekube` 中已有枚举的取值不重名（OQ-089 的教训）。
   - 注册规则（取代修复任务的"一律拒绝"，其余不变）：流式方法要么声明 `NO_SIDE_EFFECTS`，要么声明 `(idekube.stream)`，二者恰有其一，否则注册失败。`AUDITED_READ` 只用于服务端流，并须声明 `(idekube.audit_action)`；`PER_MESSAGE` 用于客户端流或双向流，并须声明 `session_audit_action`。两者都与 `(idekube.batch)` 互斥。
   - 当前声明者：`ExportTeamAuditEvents`、`ExportPlatformAuditEvents` 为 `AUDITED_READ`（`audit_action = "audit.export"`）；`RuntimeAgentService.Connect` 为 `PER_MESSAGE`（`session_audit_action = "runtime.agent.session"`，没有成员声明 `message_audit_action`，理由见第 3 条）。
2. **`AUDITED_READ`（发起审计的读流）**：
   - 认证、授权（`permission`）、资源解析与授权完成之前的失败审计与一元方法相同。
   - 在处理器发送第一条消息之前，中间件以单独的短事务写一条审计事件（`audit_action`，outcome `SUCCESS`，含义为"已授权并开始"；`details` 为请求的过滤条件、时间范围与格式，经脱敏白名单），提交后镜像到 L0。该事务失败 → 流以 `UNAVAILABLE` 结束，不发送任何数据（fail-closed，强制审计层不变）。
   - 读取本身由处理器在只读事务中执行，不在写事务内。流的完成或中断不另记审计，中断记日志（导出的内容由请求决定，开始前的审计已记录"谁导出了什么"）。
   - 不接受 `Idempotency-Key`（出现即 `INVALID_ARGUMENT/INVALID_ARGUMENT`）：重复导出是两次导出，各记一条。
3. **`PER_MESSAGE`（逐消息事务的会话流）**：
   - 流建立：认证与 service 级授权（凭据种类等于声明的 `principal`，ADR-0017 补充 0.7.2 第 2a 条）在处理器开始之前完成；不开流级事务。
   - 每条入站消息是一个**单元**：中间件先做 subject 检查（OQ-098 的 `(idekube.subject)` 字段注解；裁决前由处理器 `RequireSubject`），再为该消息开一个短事务，处理器经流包装提供的执行器在其中处理（领域服务经 `apiserver.NewJoiningTxRunner` 加入，与一元方法相同）；该消息的 `oneof` 成员声明了 `message_audit_action` 时，中间件在同一事务中写一条该动作的审计事件；提交后镜像 L0。一条消息的事务失败不影响已提交的消息；处理器决定回复错误（如 `Ack` 拒绝）还是结束流；提交结果未知按 ADR-0008 补充 0.7.2 第 3 条以 `UNAVAILABLE` 结束流、不记 FAILURE（Agent 重连后经 `Resync` 收敛）。
   - **会话审计**：第一条消息的单元事务中，中间件写 `<session_audit_action>.started`（`SUCCESS`；对 Agent 流即 `Hello` 被接受、租约已获取，`details` 含 `agent_instance_id`、epoch、凭据代与对端地址）；第一条消息被拒（如 `EPOCH_OUT_OF_RANGE`、`STALE_CREDENTIAL_GENERATION`、`SHARD_MISMATCH`）时记 FAILURE 或 DENIED 并结束流，与一元方法的失败审计相同。流结束时以单独的短事务写 `<session_audit_action>.ended`（结束原因、时长、处理的消息数与失败数）；流已结束，这条写失败只记错误日志（与 DENIED 事件的写入失败同样处理）。会话中途因授权或 subject 检查拒绝某条消息时，记一条 DENIED 并结束流（不逐条累积）。
   - **哪些消息需要逐条审计**：表达"凭据持有者要求改变平台状态"的指令消息必须声明 `message_audit_action`；凭据持有者对其作用域内状态的观察（实例、卷、快照事件，心跳，`Resync`，Supervisor 汇报）与对控制面命令的回执（`Ack`、`CommandResult`）不声明——它们引起的状态变化以领域事件记录（db spec §4.3 登记表），命令本身已在发出它的 RPC 或系统操作中审计。`RuntimeAgentService.Connect` 的客户端消息因此都不声明；今后新增的入站消息类型须在 runtime interfaces 中写明归类，常设检查（traceability §6）逐个核对。
   - 不接受 `Idempotency-Key`：消息级幂等由领域协议承担（命令的 `idempotency_key`、事件以对象 ID 与观察时间幂等）。
4. **INV-OBS-001 的适用单元**（0.7.2 proposed；0.7.3 随本 ADR accepted）：INV-OBS-001"每个成功提交的写事务恰好产生 ≥ 1 条 AuditEvent，且在同一事务中写入 outbox"按经 API 发起的**写单元**理解：一元写 RPC 的事务；批量 RPC 的每个子项与汇总（ADR-0038）；`AUDITED_READ` 的开始；`PER_MESSAGE` 的会话开始与声明了 `message_audit_action` 的消息。`PER_MESSAGE` 中未声明审计动作的消息单元、controller 的协调写回与周期任务不是 API 写操作，以领域事件与指标观察。
5. **与 ADR-0038 的关系**：两者都是 ADR-0004"一个 RPC 一个事务"的明文例外，且都由中间件（不是处理器）持有每个单元的事务边界与审计写入，"每个经 API 的状态变化都由中间件审计"因此仍是机械保证。区别：批量 RPC 是一元调用、子项清单在开始时已知、有父幂等记录、逐项审计加一条汇总；`PER_MESSAGE` 是长期流、单元数无界、没有请求级幂等、以会话审计加声明的消息审计。两者共用同一个"单元事务执行器"（在 ctx 中标记当前单元，使 `NewJoiningTxRunner` 加入该单元的事务，并防止处理器在单元之外打开独立事务，与修复任务 F1 的规则一致）。本 ADR 先于 ADR-0038 实现（T-RT-03 在 MS-01，批量 RPC 在 MS-02）；OQ-090 裁决时按此执行器对齐。

## 后果

- 正面：`RuntimeAgentService.Connect` 与审计导出可以注册，且没有让处理器自行管理事务与审计；Agent 流没有长事务；审计只记录会话与指令，规模可控；注册规则仍是"流式方法必须声明写模式"的白名单，未声明者照旧启动失败。
- 负面：新增一个方法选项、一个字段选项与流包装；Agent 流的每条入站消息一个短事务（心跳与事件的写入量与此前设计相同，只是事务边界由中间件持有）；会话结束的审计在异常退出（进程被杀）时可能缺失，由下一次会话开始的审计与领域事件 `runtime.shard.agent.changed` 补足可追溯性。
- 需同步的工件：observability spec §3（Audit Middleware）与 §13、runtime interfaces §2（`Connect` 的方法选项）、observability interfaces §1（导出方法的方法选项）、INV-OBS-001、implementation-plan（T-BASE-15c，T-RT-03 与 T-OBS 导出任务依赖它）、milestones MS-01 依赖表、traceability §6（流式方法写模式的常设检查）、README §5（OQ-100）。

## 补充（0.7.3）：所有者批准（OQ-100）

上游：所有者 2026-10-31 裁决。本补充只追加。

1. 本 ADR accepted。名称照用：方法选项 `(idekube.stream)`、字段选项 `(idekube.message_audit_action)`、取值 `AUDITED_READ` 与 `PER_MESSAGE`；决策 1 中"名称待所有者批准"随之解除。
2. INV-OBS-001 按决策 4 的"写单元"理解（已写入 invariants INV-OBS-001）。
3. 决策 3 中的 subject 检查：OQ-098 同日 decided（ADR-0017 补充 0.7.3），`PER_MESSAGE` 方法的每条入站消息由中间件按 `(idekube.subject)` 检查，同一种类的值批量查询。
