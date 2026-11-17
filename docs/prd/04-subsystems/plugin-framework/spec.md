# 子系统规格：插件框架（plugin-framework）

| 项目 | 值 |
|---|---|
| 标题 | plugin-framework 子系统规格 |
| 状态 | Review |
| 版本 | 0.7.4 |
| 最后更新 | 2026-11-02 |
| 上游依赖 | [FR-PLG-*](../../01-requirements/functional-requirements.md#plg-插件框架), [ADR-0007](../../03-architecture/adr/ADR-0007-plugin-mechanism.md), [ADR-0015](../../03-architecture/adr/ADR-0015-plugin-registration-and-call-wrapping.md), [ADR-0019](../../03-architecture/adr/ADR-0019-binaries-and-naming.md), [invariants INV-PLG-*](../../02-domain/invariants.md), G-006 |

> 0.7.4 变更（所有者 2026-11-02 授权本 session 的架构取舍）：§7 明确配置机密标记在组合、条件、数组与静态引用中的传播；未支持的动态引用在 schema 编译阶段 fail-closed（ADR-0007 补充 0.7.4）。
> 0.7.2 变更（所有者 2026-10-31 裁决）：`plugins[].methodTimeouts` decided（OQ-091）；AC-PLG-007 按里程碑拆分（milestones、acceptance-criteria）。
> 0.7.1 变更（MS-00 收尾，变更请求 B5、C3）：§7 按实现写全配置条目的字段（`type`、`enabled`、`required`、`timeout` 与 `external.{command, endpoint, tls, startupTimeout}`），FR-PLG-004 随之更正（所有者 2026-10-31 批准）；§6/§7 增加按方法覆盖截止时间的配置键 `plugins[].methodTimeouts`（proposed，命名待所有者批准，OQ-091；计划 MS-01 实现，T-PLG-05）。
> 0.6.0 变更（ARCH-095，ADR-0007 补充 0.6.0）：删除扩展点 `ide.provider.v1`；IDE 入口种类改为平台内置目录（配置注册表 `workspace.entryKinds`）。
> 0.5.0 变更（所有者 issue #1/#3）：`ide.provider.v1` 只注册入口种类与展示信息，IDE 由 idekube-container 镜像托管、模板声明可用入口（ADR-0023/0025）。
## 1. 目的

提供扩展点注册表类型、内置与外部插件的统一加载/握手/健康/超时/熔断机制、配置校验、SDK 与一致性测试。实现 FR-PLG-001 ~ FR-PLG-006。本子系统是**库 + 约定**，无独立进程。

> 0.3.1 变更：依用户 2026-10-10 裁决，内置插件由各进程的组装层显式注册，不用 `init()` 自注册或空白 import；调用包装对内置与外部插件一视同仁，由 proto 生成的装饰器实现（ADR-0015）。
> 0.3.8 变更：机密规则写明 `${env:}`/`${file:}` 由宿主配置层解析，机密只经每次调用的 `config` 传入，内置插件的 `New` 只收到不含机密的配置、不得保存机密（ARCH-062 (b)）；KeyProvider 插件的配置不得含需要解密的机密（ADR-0020 补充 0.3.8 §7）。
> 0.3.7 变更：长期流的保活义务与方法选项 `keepalive_interval`（ADR-0015 补充 0.3.7，ARCH-046）；`notify.notifier.v1` 的内置实现改为 `email`（FR-OBS-010）与 `webhook`，IDE 内通知不经插件（ADR-0020 补充 0.3.7）。
> 0.3.6 变更：新增"长期流"方法类别——空闲/心跳超时、不计入熔断、选主流出错即视为 LOST（ADR-0015 补充，ARCH-033）；宿主表统一（server 宿主 snapshotstore，supervisor 不宿主插件，ADR-0007 补充，ARCH-038）；`scheduler.scorer.v1` 对 (Cluster, Shard) 候选打分（ARCH-026）。
> 0.3.5 变更：外部插件示例统一按官方外部插件命名 `idekube-plugin-<point>-<impl>`；配置预检改为平台侧运维子命令 `idekube-platform config validate`（ADR-0019）。

## 2. 职责与边界

| 负责 | 不负责 |
|---|---|
| 扩展点注册表类型 `Point[S, T]`、扩展点描述（名称、proto 服务、基数、宿主、默认超时）与 proto 代码生成器（装饰器、直连适配器、外部客户端） | 各扩展点的业务语义（由对应子系统的 interfaces.md 定义）；某进程启用哪些内置插件（由该进程的组装层决定） |
| 插件实例生命周期：发现（配置）→ 启动/连接 → 握手 → 版本协商 → 健康 → 停止 | 插件二进制分发与安装（文档 + Helm 支持） |
| 调用包装：超时、熔断、重试策略、指标、trace 传播——**内置与外部插件一视同仁**，业务代码只能拿到包装后的实例（INV-PLG-002） | — |
| 配置 schema 校验（插件提供 JSON Schema） | — |
| SDK（Go）与脚手架、一致性测试运行器 | 非 Go SDK（proto 足以支持；社区贡献） |

## 3. 扩展点注册表（FR-PLG-001）

| 扩展点 | proto service | 宿主 | 基数 | 调用模式 | MVP 内置 |
|---|---|---|---|---|---|
| `identity.provider.v1` | `idekube.plugin.identity.v1.IdentityProvider` | server（登录）；controller（仅 `Describe`/`Health`/`ListDirectory`，目录同步，ADR-0013） | MANY | 请求-响应，超时 15 s；`ListDirectory` 为服务端流，按流总时长另设超时（默认 10 min [Assumption]） | local, oidc（ldap 为 P1，含目录同步） |
| `runtime.provider.v1` | `idekube.plugin.runtime.v1.RuntimeProvider` | agent | ONE | 请求-响应；有界流（`ExecSnapshot`/`RestoreVolume`，整体截止时间）；长期流（`WatchInstances`、`AcquireLeadership`，空闲超时，见 §6） | kubernetes |
| `storage.snapshotstore.v1` | `idekube.plugin.snapshotstore.v1.SnapshotStore` | server（配置校验与测试）+ controller + agent | MANY | 流（Put/Get，整体截止时间按方法配置，默认等于快照超时）；请求-响应（Stat/Delete/Presign，超时 10 s） | s3 |
| `scm.provider.v1` | `idekube.plugin.scm.v1.SCMProvider` | server | MANY | 请求-响应，超时 10 s | github, gitlab, generic-git |
| `audit.sink.v1` | `idekube.plugin.audit.v1.AuditSink` | controller | MANY | 批量请求，超时 30 s | database, stdout（L0 本地审计文件是核心内建，不经插件，ADR-0014） |
| `notify.notifier.v1` | `idekube.plugin.notify.v1.Notifier` | controller（`global_lease` 持有者上的 Notifier） | MANY | 请求-响应，超时 10 s | `email`（0.3.7，SMTP，FR-OBS-010）、`webhook`（P1）；IDE 内通知不是插件，由 workspace 投递队列与 Shard 租约持有者投递（ADR-0020 补充 0.3.7） |
| ~~`ide.provider.v1`~~ | — | 0.6.0 删除（ADR-0007 补充 0.6.0，ARCH-095）：入口种类为平台内置目录 `workspace.entryKinds`（`vscode-web`、`jupyter`、`desktop`、`terminal`、`jetbrains-gateway`） | — | — | — |
| `scheduler.scorer.v1` | `idekube.plugin.scheduler.v1.Scorer` | controller | MANY | 请求-响应，超时 2 s；候选为 (Cluster, Shard) 对（0.3.6） | capacity, affinity, region |
| `crypto.keyprovider.v1` | `idekube.plugin.crypto.v1.KeyProvider` | server + controller | ONE | 请求-响应，超时 5 s | file |
| `authz.hook.v1`（P2） | `idekube.plugin.authz.v1.AuthorizationHook` | server | MANY | 请求-响应，超时 500 ms，失败 = DENY（fail-closed） | — |

## 4. 插件生命周期

```mermaid
stateDiagram-v2
  [*] --> CONFIGURED : 配置加载并 schema 校验通过
  CONFIGURED --> STARTING : builtin: 调用组装层注册的构造函数; external: 拉起进程 或 连接 endpoint
  STARTING --> HANDSHAKING : 进程就绪 / 连接建立
  HANDSHAKING --> READY : Describe 返回且 interfaceVersions ∩ 核心支持 ≠ ∅
  HANDSHAKING --> INCOMPATIBLE : 版本不交 / 扩展点不匹配
  READY --> UNHEALTHY : 健康检查连续 3 次失败 / 熔断打开
  UNHEALTHY --> READY : 健康恢复
  READY --> STOPPING : 关闭 / 配置移除
  UNHEALTHY --> STOPPING
  STOPPING --> [*]
  INCOMPATIBLE --> [*] : 启动失败 (必需插件) 或 禁用 (可选插件)
```

**SM-Plugin** 状态：`CONFIGURED`、`STARTING`、`HANDSHAKING`、`READY`、`UNHEALTHY`、`INCOMPATIBLE`、`STOPPING`。

必需插件（`required: true`，如唯一的 KeyProvider、Agent 的 RuntimeProvider）不可用 → 宿主进程 `/readyz` 失败；可选插件不可用 → 对应功能降级。

## 5. 外部插件握手（FR-PLG-003）

- **宿主拉起模式**：`command: [/opt/idekube/plugins/idekube-plugin-identity-ldap]`；插件启动后在 stdout 打印一行：`IDEKUBE_PLUGIN|1|identity.provider.v1|1.0,1.1|unix:///tmp/idekube-plugin-identity-ldap.sock`；宿主连接；stdin 关闭 = 停止信号。
- **Sidecar/远程模式**：`endpoint: idekube-plugin-identity-ldap.idekube.svc:9500`，`tls: { ca, cert, key }`（mTLS 必需，除 Unix socket）。
- **命名**：官方外部插件的可执行文件名与 Service 名为 `idekube-plugin-<point>-<impl>`，对应源码目录 `plugins/<point>/<impl>/`（ADR-0019 决策 6）；第三方插件不受此约束。
- 握手 RPC：所有插件实现 `idekube.plugin.core.v1.PluginInfo.Describe` → `{name, version, extensionPoint, interfaceVersions[], configSchema, required capabilities}`。
- 认证：宿主 → 插件携带 `x-idekube-plugin-token` 防止未授权调用。拉起模式下令牌由宿主写入插件进程 stdin 的首行（之后 stdin 保持打开，关闭即停止信号），**不经环境变量或文件**；Sidecar/远程模式以 mTLS 认证（Unix socket 时以宿主配置的令牌引用 `${file:}` 提供，属平台组件凭据，NFR-SEC-010）。

## 6. 调用包装（INV-PLG-002，ADR-0015）

**适用范围**：所有扩展点的所有方法，内置与外部插件一视同仁。实现方式是 proto 生成的装饰器：仓库内 buf 插件为每个 `idekube.plugin.*.v1` 服务生成实现客户端接口 T 全部方法的装饰器，每个方法都经 `Invoker` 执行下表策略；`Point` 只返回装饰后的实例，业务代码在结构上无法绕过（§6.1）。外部插件的 gRPC 连接上只保留传输层拦截器（插件令牌、`x-idekube-interface-version`），策略只在装饰器中执行一次。

| 机制 | 默认 |
|---|---|
| 超时 | 按扩展点表；可按插件在配置中覆盖（`plugins[].timeout`，已实现）；按方法覆盖为 `plugins[].methodTimeouts`（§7；0.7.1 提出，0.7.2 decided，OQ-091，所有者 2026-10-31 批准；T-PLG-05 实现前只有按插件的覆盖）；截止时间优先级：配置的按方法覆盖 > proto 方法选项 `default_deadline` > `plugins[].timeout` > 扩展点 `default_timeout`（前一项为 0.7.1 proposed，其余已实现）；有界流为整体截止时间；**长期流**（方法选项 `long_lived_stream = true`）不设整体截止时间，改为空闲/心跳超时（0.3.6，ADR-0015 补充）；0.3.7：长期流必须同时声明 `keepalive_interval`，实现方在无业务消息时按间隔发送保活消息，`idle_timeout` 取其整数倍（默认 3 倍），未声明即代码生成报错（ADR-0015 补充 0.3.7，ARCH-046） |
| 熔断 | 每个插件实例一个：连续 5 次失败打开 30 s；半开探测；长期流的建立失败与中途断开不计入熔断（否则熔断会挡住选主与观察流） |
| 重试 | 仅在 proto 中以方法选项标注为幂等只读的方法（`Describe`、`Health`、`Stat`、`ParseContextURL` 等）重试 2 次；写方法与流式方法不重试（由上层业务以幂等键重试；长期流由上层按自身语义重建） |
| 长期流的失效语义 | 流的任何错误、断开或空闲超时都以终止事件交给上层；`AcquireLeadership` 的终止一律视为 `LOST`，Agent 立即停止变更调用（INV-RT-009）；外部 Provider 进程崩溃同样表现为流断开 |
| 指标 | `idekube_plugin_calls_total{plugin, method, outcome}`、`idekube_plugin_call_duration_seconds`、`idekube_plugin_health{plugin}`、`idekube_plugin_circuit_open{plugin}` |
| trace | 内置：经 `context` 传递；外部：gRPC metadata 传播 `traceparent` |
| 错误 | 插件返回的未知错误码包装为 `UNAVAILABLE`；内置插件 panic 视为缺陷，不 `recover()`（fail fast） |
| 机密 | 配置中的机密（`${env:}`/`${file:}` 引用由宿主配置层在启动时解析；库中加密存储的由宿主解密）以 `google.protobuf.Struct` 的 `config` 传入每次调用（如 `IdentityProvider.BeginAuth.config`、`Notifier.Send` 的 `SendRequest.config`）；不通过 env/文件传给插件。内置插件同样适用：`Builtin.New` 只收到经 schema 标记剔除机密字段后的配置，插件实例不得保存机密（0.3.8，ARCH-062 (b)）。KeyProvider（`crypto.keyprovider.v1`）是例外中的例外：它自身的凭据不能依赖 crypto 解密，只能来自 `${env:}`/`${file:}` 引用（ADR-0020 补充 0.3.8 §7） |

### 6.1 注册与组装（ADR-0015）

- `internal/core/plugin` 提供泛型类型 `Point[S, T]`（S = proto 生成的服务端接口，由插件实现；T = proto 生成的客户端接口，由业务代码调用），每个扩展点一个实例；没有包级注册表、包级变量或 `init()`。
- 各进程组装层（`internal/{server,controller,gateway,agent}/`）定义本进程的扩展点聚合结构（字段为各 `*plugin.Point[S, T]`），只注册本进程宿主的内置插件（§3 宿主列），按配置 `Build`，再通过构造函数注入子系统。聚合结构只存在于组装层，`core/plugin` 不依赖任何模块接口，不形成循环导入。
- `Build` 时：内置插件 → 调用构造函数得到 S → 生成的直连适配器得到 T（不序列化，流式方法以有界 channel 桥接）；外部插件 → 拉起/连接、握手、版本协商 → 生成的 gRPC 客户端得到 T；两者都再经生成的装饰器包装后才对外可见。
- 构造函数签名 `func(ctx context.Context, config json.RawMessage) (S, error)`；宿主依赖（DB、其他子系统接口）由组装层以闭包捕获，不经全局查找。
- 业务模块拿不到 S：内置实现位于 `plugins/**`，`internal/core/**` 不得导入（depguard，INV-PLG-001）。
- 测试自行 `NewPoint` 并只注册 fake；fake 同样经过装饰器，可验证超时与熔断。
- 静态检查：golangci-lint 启用 `gochecknoinits`，并禁止对 `plugins/**` 的空白导入。

## 7. 配置项（FR-PLG-004）

```yaml
plugins:
  - name: oidc
    extensionPoint: identity.provider.v1
    mode: builtin
    enabled: true
  - name: ldap-corp
    extensionPoint: identity.provider.v1
    mode: external
    enabled: true
    required: false
    external:
      command: ["/opt/idekube/plugins/idekube-plugin-identity-ldap"]      # 或 endpoint
      # endpoint: idekube-plugin-identity-ldap.idekube.svc:9500
      # tls: { caFile: ..., certFile: ..., keyFile: ... }
      startupTimeout: 30s
    timeout: 15s             # 每次调用的截止时间，覆盖扩展点默认值；未设置时用扩展点默认值
    methodTimeouts:          # 0.7.2 decided（OQ-091，所有者 2026-10-31 批准；MS-01 的 T-PLG-05 实现）：按方法覆盖截止时间，优先于 proto 的 default_deadline
      ListDirectory: 10m     # 键为该扩展点 proto 服务中的方法名；有界流为整体截止时间；长期流（long_lived_stream）没有整体截止时间，不能在此设置
    config: { ... }          # 由插件 configSchema 校验
  - name: kubernetes
    extensionPoint: runtime.provider.v1
    mode: builtin
    required: true
    config: { leaderElection: { leaseDuration: 15s } }   # 0.3.4：namespaceStrategy 取消；Shard 作用域与 Cluster 级 Provider 配置由控制面经 Configure 下发（ADR-0018）
  - name: vault-kms
    extensionPoint: crypto.keyprovider.v1
    mode: external
    required: true
    external: { endpoint: idekube-plugin-crypto-vault.idekube.svc:9500, tls: {...} }
```

字段（0.7.1 按实现 `internal/config` 的 `PluginConfig` 写全，FR-PLG-004）：`name`（必填）、`type`（内置实现名，默认等于 `name`）、`extensionPoint`（必填）、`mode`（`builtin`|`external`，必填）、`enabled`（默认 `true`）、`required`（默认 `false`）、`timeout`、`external`（`mode: external` 时：`command` 或 `endpoint`、`tls.{caFile, certFile, keyFile}`、`startupTimeout`）、`config`；以及 0.7.1 proposed、0.7.2 所有者裁决 decided 的 `methodTimeouts`（OQ-091）。审计 Sink 是 `audit.sink.v1` 的插件，但在 `observability.audit.sinks[]` 中配置（observability spec §7），校验错误的路径为 `observability.audit.sinks[i]`。

校验规则：`extensionPoint` 必须已注册；`ONE` 基数扩展点只能有一个 `enabled`；`required` 插件缺失 → 启动失败，错误包含路径 `plugins[3].config.storageClass: required`；（0.7.2 decided，OQ-091）`methodTimeouts` 的键必须是该扩展点服务的非长期流方法，值为正，否则配置校验失败（`idekube-platform config validate` 同样检查）。

**配置 schema 的机密契约**（0.7.4，ADR-0007 补充）：`x-idekube-secret` 必须为 boolean；值为 `true` 时标记的值在构造内置插件前剔除，校验错误不输出这些值。被标记的对象属性删除，数组项替换为 `null` 以保持其他索引不变。标记以编译后的 schema 元数据解释，覆盖对象属性（含 `patternProperties`、`additionalProperties`、`unevaluatedProperties`）、数组项（含 tuple、`prefixItems`、`contains`、`unevaluatedItems`）、组合 `allOf` / 适用的 `anyOf` / `oneOf` 分支、条件 `if` / `then` / `else`、依赖 schema 与静态 `$ref`；静态递归、`$anchor` 与嵌套 `$id` 不使标记失效。剔除前先在原配置上判定适用分支，不能因先删机密值而改变分支选择。错误诊断对可能含机密的分支保守脱敏。`if` 选择器中的显式机密标记不论条件匹配或不匹配都参与保密保护，包括选择器根值与嵌套属性；保密扫描本身不改变 JSON Schema 的标准已求值判定，`unevaluatedProperties` / `unevaluatedItems` 的适用位置仍按原配置的标准求值结果决定，不能因已扫描一个节点的机密标记而漏掉这些位置。

`$dynamicRef` / `$recursiveRef` 的动态绑定保密语义尚未支持：schema 节点出现这两个关键字时在注册/编译阶段返回 error，`Builtin.New` 不执行；`idekube-platform config validate` 同样失败。普通配置属性的名字等于这两个字符串不构成拒绝理由。未来支持动态引用须先补相应机密传播和覆盖测试，再修订 ADR；不得在当前限制下按静态引用近似处理。

2019-09 之前的 JSON Schema draft 中，`$ref` 的同级关键字通常被标准校验器忽略；因此 `$ref` 节点同时含 `properties` / `items` / `allOf` 等会应用子 schema 的同级关键字时，当前平台在注册/编译阶段 fail-closed，并提示把这些子 schema 移到引用外的 `allOf` 中。不能让被忽略的子 schema 中的机密标记形成虚假的保护。直接与 `$ref` 同级的 `x-idekube-secret` 仍由平台扩展保留；`definitions` 等非应用关键字无需因此禁止；2019-09 及之后的静态 `$ref` 同级 schema 按标准处理。此限制与动态引用拒绝互相独立。

**file KeyProvider 轮换**（0.7.4，ADR-0007 补充）：可写密钥文件的 `Rotate` 以稳定派生的 `target + ".lock"`（`target` 是 `filepath.EvalSymlinks(keyFile)` 得到的规范化目标路径）（`0600` 普通文件）跨实例/进程串行，非阻塞锁竞争返回 `ABORTED`；持锁重新读盘、分配唯一的新版本、原子持久化并刷新内存后才确认，保留全部旧 KEK。锁文件关闭后不删除，拒绝符号链接与不安全权限；具体错误和只读挂载路径见 interfaces §5。不增加配置键或依赖。

## 8. SDK 与一致性测试（FR-PLG-006）

- Go SDK：`github.com/idekube-project/idekube-platform/pkg/plugin/sdk`：`sdk.Serve(sdk.Config{ExtensionPoint, Impl, Versions})` 处理握手/健康/日志/trace。
- 脚手架：`idekube plugin init --extension-point runtime.provider.v1 --lang go`。
- 一致性测试：`idekube plugin conformance --extension-point runtime.provider.v1 --endpoint ...`，用例见 runtime/spec.md §12 与 identity/interfaces.md 契约；通过后输出报告（JSON），纳入插件 README。

## 9. 依赖

无（被所有子系统依赖）；仅依赖 gRPC、JSON Schema 库。

## 10. 失败行为

| 失败 | 行为 |
|---|---|
| 必需插件握手失败 | 进程启动失败，退出码 3，日志指明插件与原因 |
| 可选插件崩溃（拉起模式） | 自动重启（指数退避，最多 5 次/10 min）；期间 `UNHEALTHY` |
| 调用超时 | 返回 `DEADLINE_EXCEEDED`；计入熔断 |
| 配置 schema 校验失败 | 启动失败（fail-fast）；`idekube-platform config validate` 可预检（ADR-0019） |
| 插件返回未知错误码 | 包装为 `UNAVAILABLE` 并记录 |
| 同一扩展点重复注册同名内置插件 / `Build` 之后再 `Register` | `Register` 返回 error，组装失败，进程启动失败（`PLUGIN_DUPLICATE` / `PLUGIN_POINT_SEALED`） |
| 配置启用的 builtin 插件未在本进程注册 | 启动失败，错误指明 `plugins[i].name` 与宿主进程（`PLUGIN_NOT_REGISTERED`） |
| 内置插件调用超时 / 连续失败 | 与外部插件相同：`DEADLINE_EXCEEDED`、计入熔断与指标（INV-PLG-002） |

## 11. 可观测性

见 §6 指标；审计：`plugin.started|stopped|unhealthy|recovered|incompatible`。

## 12. 验收标准（指针）

AC-PLG-*、AC-INV-PLG-*、FS-019。
