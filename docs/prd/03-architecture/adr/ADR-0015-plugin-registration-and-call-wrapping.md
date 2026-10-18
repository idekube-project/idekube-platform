# ADR-0015：插件注册与调用包装（组装层显式注册 + 生成式装饰器）

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed；0.3.6 补充：长期流的包装语义；0.3.7 补充：长期流的保活义务 |
| 日期 | 2026-10-10 |
| 关联需求 | FR-PLG-001, FR-PLG-002, FR-PLG-003, FR-PLG-005, INV-PLG-001, INV-PLG-002, AC-PLG-002, AC-PLG-007, G-006 |
| 补充 | [ADR-0007](ADR-0007-plugin-mechanism.md)：双模与"同一 proto 接口"的决策不变，本 ADR 决定内置插件如何注册、以及包装如何对内置与外部插件一视同仁 |
| 上游 | 用户 2026-10-10 裁决："在进程组装层显式注册 plugin"（不用 `init()` 自注册，也不用空白 import） |

## 背景

0.3.0 及之前的 plugin-framework 接口写的是"内置插件在 `init()` 中注册"到包级全局注册表，以及"调用包装：自动用于 external，内置可选"。前者与仓库约定冲突（应用级单例只在启动前初始化一次，不得放在 `init()` 或包加载时）；后者违反 INV-PLG-002（任何插件调用都有超时）——内置插件的调用若可以不经包装，超时、熔断、指标与 trace 都无从保证。需要决定：注册表放在哪里、由谁注册、类型如何表达，以及包装如何实现才能让业务代码在结构上无法绕过。

## 决策驱动因素

1. INV-PLG-002：每次插件调用都有超时与熔断，内置与外部一视同仁，业务代码不能绕过。
2. 无包级可变单例、无 `init()` 注册；测试可以各自构造注册表并只放入 fake。
3. 无循环导入：`internal/core/plugin` 不能依赖各模块的接口或"全部扩展点"的聚合类型；`internal/core/**` 不能导入 `plugins/**`（INV-PLG-001）。
4. 内置插件的热路径（Agent 内的 RuntimeProvider、快照数据流 `Put`/`Get`、审计批量投递）不应为统一包装付出序列化与拷贝开销。
5. proto 是扩展点接口的唯一真相源：新增方法时不能出现"漏包装"的方法。
6. 不引入新的第三方依赖。

## 备选方案

### 注册

| 方案 | 评估 |
|---|---|
| R1 `init()` 自注册到包级全局表 + 在 `main` 中空白 import 插件包（0.3.0 文字） | 违反仓库约定；隐式耦合（是否启用取决于 import 列表）；测试共享全局状态；用户已否决 |
| R2（选定）每个进程的组装层（`internal/{server,controller,gateway,agent}/`）显式构造扩展点注册表、显式注册本进程宿主的内置插件，再通过构造函数注入各子系统 | 依赖关系在组装代码中一目了然；测试各自构造；无全局状态 |

### 包装

| 方案 | 评估 |
|---|---|
| W1 包装只用于外部插件，内置可选（0.3.0 文字） | 违反 INV-PLG-002 |
| W2 内置插件也走进程内 gRPC（`bufconn` 或进程内 channel），复用 gRPC 拦截器 | 一条拦截器链覆盖两种插件；但每次调用都要序列化/反序列化与拷贝，快照数据流与审计批量开销明显；进程内 channel 需要新增第三方依赖 |
| W3（选定）由 proto 生成每个插件服务的装饰器与直连适配器：仓库内的 buf 插件为每个 `idekube.plugin.*.v1` 服务生成 (a) 直连适配器（把内置插件实现的服务端接口 S 适配为客户端接口 T，流式方法用有界 channel 桥接，不序列化）、(b) 装饰器（实现 T 的每一个方法，统一经 `Invoker` 施加截止时间、熔断、指标、`traceparent` 与只读重试）、(c) 外部 gRPC 客户端构造 | 内置无序列化开销；装饰器由生成器覆盖全部方法，新增方法自动被包装；不需要新依赖（生成器只用已依赖的 `google.golang.org/protobuf/compiler/protogen`）；代价是维护一个生成器 |

## 决策

1. **类型**：`internal/core/plugin` 提供泛型类型 `Point[S, T]`（原暂名 `Point[T]`；S = proto 生成的服务端接口，由插件实现；T = proto 生成的客户端接口，由业务代码调用），每个扩展点一个实例，内部是"名字 → 构造函数"表与构建后的实例表。方法均为普通方法（Go 方法不能带类型参数）：`Register(Builtin[S]) error`、`Build(ctx, []PluginConfig) error`、`Get(name) (T, error)`、`All() map[string]T`、`One() (T, error)`。不存在包级注册表或包级变量。
2. **注册**：每个进程的组装层定义本进程的扩展点聚合结构（如 `internal/server` 中的 `plugins` 结构体，字段为各个 `*plugin.Point[S, T]`），只注册该进程宿主的内置插件（宿主分配见 ADR-0007 决策 2 与 ADR-0013），随后按配置 `Build`，再把各 `Point` 通过构造函数注入子系统。聚合结构只存在于组装层，因此 `core/plugin` 不依赖任何模块接口，不形成循环导入。构造函数签名为 `func(ctx context.Context, config json.RawMessage) (S, error)`，宿主依赖（DB、其他子系统接口）由组装层以闭包捕获。
3. **包装不可绕过**：`Build` 对内置插件调用构造函数得到 S，经生成的直连适配器得到 T；对外部插件握手后用生成的 gRPC 客户端得到 T；两者**都**经生成的装饰器包装后才存入实例表。`Get`/`All`/`One` 只返回包装后的 T。业务模块拿不到 S：S 的实现位于 `plugins/**`，而 `internal/core/**` 不得导入 `plugins/**`（depguard，INV-PLG-001），所以业务代码在结构上无法构造或调用未包装的插件。
4. **Invoker 语义**（两种插件相同）：按扩展点/方法的截止时间（流式方法为整体截止时间）；每个插件实例一个熔断器；指标 `idekube_plugin_calls_total{plugin, method, outcome}`、`idekube_plugin_call_duration_seconds`；传播 `traceparent`；仅对在 proto 中以方法选项标注为幂等只读的方法（`Describe`、`Health`、`Stat`、`ParseContextURL` 等）做有限重试，流式方法与写方法不重试；未知错误映射为 `UNAVAILABLE`。内置插件的 panic 视为缺陷，不做 `recover()`（fail fast）。外部插件的 gRPC 连接上只保留传输层拦截器（插件令牌、接口版本元数据），策略只在装饰器中执行一次，避免重复计数。
5. **测试**：测试自行 `plugin.NewPoint(...)` 并只注册 fake；fake 同样经过生成的装饰器，因此测试也能验证超时与熔断。
6. **静态检查**：golangci-lint 启用 `gochecknoinits`（禁止 `init()`）与禁止对 `plugins/**` 的空白导入；depguard 维持 INV-PLG-001。
7. **生成器**：仓库内 buf 插件（暂名 `protoc-gen-idekube-plugin`），经 Make 的 codegen 目标运行，产物进入 `internal/gen/`，与 `.proto` 同一变更提交。

## 后果

- 正面：INV-PLG-002 对内置与外部插件同等成立且可测试；无全局状态、无 `init()`；内置热路径无序列化开销；新增 proto 方法自动获得包装；组装代码即"本进程启用了哪些插件"的清单。
- 负面：需要实现并维护一个代码生成器（含流式方法的桥接）；组装层代码随扩展点数量增长（每个进程十余行注册代码）。
- 需同步的工件：FR-PLG-002、INV-PLG-002、plugin-framework spec/interfaces、architecture §7、AC-PLG-007、T-BASE-07、T-PLG-02。

## 补充（0.3.6）：长期流的包装语义

上游：评审发现 ARCH-033。

- 方法分三类，由 proto 方法选项声明：请求-响应、有界流（如 `Put`/`Get`、`ListDirectory`，整体截止时间）、**长期流**（新增选项 `long_lived_stream = true`，如 `WatchInstances`、`AcquireLeadership`）。
- 长期流不设整体截止时间，改为**空闲/心跳超时**（流上超过该时长无任何消息即判定失效），超时值按方法配置；长期流的建立失败与中途断开**不计入熔断器**，也不重试（由上层业务按自身语义重建）。
- `AcquireLeadership` 流的任何错误、断开或空闲超时，一律视为 `LOST`（失效安全）：Agent 立即停止变更调用（INV-RT-009）。外部 Provider 进程崩溃同样表现为流断开，因此同样是 `LOST`。
- 验收：AC-PLG-007 增加长期流用例；runtime 一致性测试第 13 项增加"外部 Provider 进程被杀"变体。

## 补充（0.3.7）：长期流的保活义务

上游：评审发现 ARCH-046（`reviews/2026-10-16-architecture-v0.3.6.md`）。本补充只追加；修正 0.3.6 补充中"空闲/心跳超时"的适用前提。

- 0.3.6 补充只规定了空闲超时，没有规定流上必须有消息：稳定持有 leadership 的 `AcquireLeadership` 流在 `ACQUIRED` 之后不再有消息，空闲超时到期即被判 `LOST`，造成周期性的"假失主"；没有工作空间变化的 Shard 上 `WatchInstances` 同样会周期性重建。
- **保活义务**：声明 `long_lived_stream = true` 的方法必须同时声明 `keepalive_interval`（新方法选项），实现方（内置与外部插件一视同仁）在无业务消息时按该间隔发送保活消息；`idle_timeout` 取 `keepalive_interval` 的整数倍（默认 3 倍 [Assumption，A-012]）。空闲超时只对声明了保活义务的流生效；未声明 `keepalive_interval` 的长期流方法在代码生成时报错。
- 消息形态：`AcquireLeadership` 的 `LeadershipEvent.Kind` 增加 `HELD{term}`，leader 在持有期间按间隔发送；`WatchInstances` 改为返回 `WatchInstancesResponse{oneof {InstanceEvent event; Keepalive keepalive}}`（首个发布之前允许直接修改，ADR-0008 补充 0.3.6）。
- 验收：Provider 一致性测试要求实现方按间隔发送保活；保持 leadership 达空闲超时的 10 倍以上，期间不出现 `LOST`，Agent 不停止变更调用；内置与外部 Provider 各跑一遍（AC-PLG-007、runtime 一致性测试第 13 项）。
