# 子系统规格：插件框架（plugin-framework）

| 项目 | 值 |
|---|---|
| 标题 | plugin-framework 子系统规格 |
| 状态 | Draft |
| 版本 | 0.3.0 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [FR-PLG-*](../../01-requirements/functional-requirements.md#plg-插件框架), [ADR-0007](../../03-architecture/adr/ADR-0007-plugin-mechanism.md), [invariants INV-PLG-*](../../02-domain/invariants.md), G-006 |

## 1. 目的

提供扩展点注册表、内置与外部插件的统一加载/握手/健康/超时/熔断机制、配置校验、SDK 与一致性测试。实现 FR-PLG-001 ~ FR-PLG-006。本子系统是**库 + 约定**，无独立进程。

## 2. 职责与边界

| 负责 | 不负责 |
|---|---|
| 扩展点定义注册（名称、proto 服务、基数、宿主） | 各扩展点的业务语义（由对应子系统的 interfaces.md 定义） |
| 插件实例生命周期：发现（配置）→ 启动/连接 → 握手 → 版本协商 → 健康 → 停止 | 插件二进制分发与安装（文档 + Helm 支持） |
| 调用包装：超时、熔断、重试策略、指标、trace 传播 | — |
| 配置 schema 校验（插件提供 JSON Schema） | — |
| SDK（Go）与脚手架、一致性测试运行器 | 非 Go SDK（proto 足以支持；社区贡献） |

## 3. 扩展点注册表（FR-PLG-001）

| 扩展点 | proto service | 宿主 | 基数 | 调用模式 | MVP 内置 |
|---|---|---|---|---|---|
| `identity.provider.v1` | `idekube.plugin.identity.v1.IdentityProvider` | server（登录）；controller（仅 `Describe`/`Health`/`ListDirectory`，目录同步，ADR-0013） | MANY | 请求-响应，超时 15 s；`ListDirectory` 为服务端流，按流总时长另设超时（默认 10 min [Assumption]） | local, oidc（ldap 为 P1，含目录同步） |
| `runtime.provider.v1` | `idekube.plugin.runtime.v1.RuntimeProvider` | agent | ONE | 请求-响应 + 流（Watch） | kubernetes |
| `storage.snapshotstore.v1` | `idekube.plugin.snapshotstore.v1.SnapshotStore` | agent + controller | MANY | 流（Put/Get） | s3 |
| `scm.provider.v1` | `idekube.plugin.scm.v1.SCMProvider` | server | MANY | 请求-响应，超时 10 s | github, gitlab, generic-git |
| `audit.sink.v1` | `idekube.plugin.audit.v1.AuditSink` | controller | MANY | 批量请求，超时 30 s | database, stdout（L0 本地审计文件是核心内建，不经插件，ADR-0014） |
| `notify.notifier.v1` | `idekube.plugin.notify.v1.Notifier` | controller | MANY | 请求-响应，超时 10 s | ide |
| `ide.provider.v1` | `idekube.plugin.ide.v1.IDEProvider` | server（注册）/ supervisor（启动描述） | MANY | 描述型（返回镜像/命令/探针） | vscode-web |
| `scheduler.scorer.v1` | `idekube.plugin.scheduler.v1.Scorer` | controller | MANY | 请求-响应，超时 2 s | capacity, affinity, region |
| `crypto.keyprovider.v1` | `idekube.plugin.crypto.v1.KeyProvider` | server + controller | ONE | 请求-响应，超时 5 s | file |
| `authz.hook.v1`（P2） | `idekube.plugin.authz.v1.AuthorizationHook` | server | MANY | 请求-响应，超时 500 ms，失败 = DENY（fail-closed） | — |

## 4. 插件生命周期

```mermaid
stateDiagram-v2
  [*] --> CONFIGURED : 配置加载并 schema 校验通过
  CONFIGURED --> STARTING : builtin: 构造; external: 拉起进程 或 连接 endpoint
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

- **宿主拉起模式**：`command: [/opt/idekube/plugins/ldap-idp]`；插件启动后在 stdout 打印一行：`IDEKUBE_PLUGIN|1|identity.provider.v1|1.0,1.1|unix:///tmp/idk-ldap.sock`；宿主连接；stdin 关闭 = 停止信号。
- **Sidecar/远程模式**：`endpoint: ldap-idp.idekube.svc:9500`，`tls: { ca, cert, key }`（mTLS 必需，除 Unix socket）。
- 握手 RPC：所有插件实现 `idekube.plugin.core.v1.PluginInfo.Describe` → `{name, version, extensionPoint, interfaceVersions[], configSchema, required capabilities}`。
- 认证：宿主 → 插件携带 `x-idekube-plugin-token`（配置或拉起时通过 env 传递）防止未授权调用。

## 6. 调用包装

| 机制 | 默认 |
|---|---|
| 超时 | 按扩展点表；可被配置覆盖 |
| 熔断 | 连续 5 次失败打开 30 s；半开探测 |
| 重试 | 仅幂等只读调用（Describe/Health/Stat/ParseContextURL）重试 2 次；写调用不重试（由上层业务重试） |
| 指标 | `idekube_plugin_calls_total{plugin, method, outcome}`、`idekube_plugin_call_duration_seconds`、`idekube_plugin_health{plugin}`、`idekube_plugin_circuit_open{plugin}` |
| trace | gRPC metadata 传播 `traceparent` |
| 机密 | 配置中的机密在宿主解密后以 `google.protobuf.Struct` 传入每次调用；不通过 env/文件 |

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
      command: ["/opt/idekube/plugins/idekube-ldap-idp"]      # 或 endpoint
      # endpoint: ldap-idp.idekube.svc:9500
      # tls: { caFile: ..., certFile: ..., keyFile: ... }
      startupTimeout: 30s
    timeout: 15s
    config: { ... }          # 由插件 configSchema 校验
  - name: kubernetes
    extensionPoint: runtime.provider.v1
    mode: builtin
    required: true
    config: { namespaceStrategy: per-team, storageClass: fast-ssd }
  - name: vault-kms
    extensionPoint: crypto.keyprovider.v1
    mode: external
    required: true
    external: { endpoint: idekube-vault-kp.idekube.svc:9500, tls: {...} }
```

校验规则：`extensionPoint` 必须已注册；`ONE` 基数扩展点只能有一个 `enabled`；`required` 插件缺失 → 启动失败，错误包含路径 `plugins[3].config.storageClass: required`。

## 8. SDK 与一致性测试（FR-PLG-006）

- Go SDK：`github.com/idekube/idekube/pkg/plugin/sdk`：`sdk.Serve(sdk.Config{ExtensionPoint, Impl, Versions})` 处理握手/健康/日志/trace。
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
| 配置 schema 校验失败 | 启动失败（fail-fast）；`idekube config validate` 可预检 |
| 插件返回未知错误码 | 包装为 `UNAVAILABLE` 并记录 |

## 11. 可观测性

见 §6 指标；审计：`plugin.started|stopped|unhealthy|recovered|incompatible`。

## 12. 验收标准（指针）

AC-PLG-*、AC-INV-PLG-*、FS-019。
