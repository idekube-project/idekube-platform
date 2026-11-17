# 子系统接口：插件框架（plugin-framework）

| 项目 | 值 |
|---|---|
| 标题 | plugin-framework 子系统接口 |
| 状态 | Review |
| 版本 | 0.7.4 |
| 最后更新 | 2026-11-02 |
| 上游依赖 | [spec.md](spec.md), [ADR-0007](../../03-architecture/adr/ADR-0007-plugin-mechanism.md), [ADR-0015](../../03-architecture/adr/ADR-0015-plugin-registration-and-call-wrapping.md) |

> 实现同步（MS-00 复审，2026-11-02）：配置机密标记通过 JSON Schema vocabulary 编译保存，组合 schema 按原始配置选择生效分支后剔除机密；新增失败分支诊断脱敏。支持静态 `$ref`（含递归、anchor、嵌套 `$id`），在实际 schema 节点出现 `$dynamicRef` 或 `$recursiveRef` 时注册/编译返回 error，不构造插件；普通配置属性同名不受影响。`x-idekube-secret` 必须是 boolean。被标记的对象属性删除，数组项替换为 `null`，保持其余索引不变。2019-09 之前的 draft 中，`$ref` 同级的子 schema 应用关键字（如 `properties`、`items`、`allOf`）在标准语义中被忽略，当前注册/编译会拒绝并要求移到引用外的 `allOf`；直接的同级 `x-idekube-secret` 仍保留，`definitions` 等非应用关键字不因此被拒绝，现代 draft 的静态引用同级 schema 按标准处理。`if` 选择器中的显式机密标记在条件匹配与不匹配时均传播；保密扫描本身不改变标准已求值判定，`unevaluatedProperties` / `unevaluatedItems` 仍按原配置的标准求值结果解释。

> 实现同步（T-BASE-08b，2026-10-31）：§7 `Point` 增加 `Validate`（与 `Build` 相同的校验，不构造插件、不封存 Point，供 `idekube-platform config validate` 与启动共用）；`PluginConfig` 增加 `Path`（不在 `plugins` 列表中的条目在错误中的路径，如 `observability.audit.sinks[i]`）。
> 实现同步（T-BASE-07，2026-10-31）：§1 增加服务选项 `extension_point`（`ExtensionPointSpec`，51006）与代码生成器的校验规则，`PluginInfo` 的 `Describe`/`Health` 标注 `idempotent_read`，`ShutdownRequest` 为空消息；§7 按实现同步：生成代码位于子包 `<go 包名>plugin`，`PluginConfig` 按 spec §7 的配置形态（`Index`、`Required`、`Timeout`、`External`），`InvokerFactory.For` 接收 `PluginConfig`，补充 `InvokerOptions`、`MethodSpec` 与生成代码调用的 `Invoke*`/`Local*` 函数、错误值与 `Reason`。
> 0.6.0 变更：删除 §3 `ide.provider.v1`（ARCH-095、ARCH-091 C7）。
> 0.4.0 变更：§3~§6 的 proto 块写明包名，`PlacementCandidate` 的跨包引用写全限定名（ARCH-077）；插件接口不属于"每个 RPC 恰好一个授权声明"的范围，以插件传输层鉴权（ADR-0017 补充 0.4.0 第 1 条）；`PluginAdminService` 的权限已写在定义行。
> 0.3.9 变更：补齐 `Cardinality`、`PluginConfig`、`Invoker`、`InvokerFactory` 的定义（ARCH-066）。
> 0.3.8 变更：`Builtin.New` 收到的配置不含机密字段（schema 中以 `x-idekube-secret` 标记），机密只经每次调用传入（ARCH-062 (b)）。
> 0.3.7 变更：方法选项新增 `keepalive_interval`，长期流的空闲超时只对声明了保活义务的流生效（ADR-0015 补充 0.3.7，ARCH-046）。
> 0.3.6 变更：方法选项新增 `long_lived_stream`（ADR-0015 补充）；`ClusterCandidate` 改为 `PlacementCandidate`（含 `shard_id` 与 `capacity_source`，ARCH-026）；插件宿主标识 `agent:<shardId>`。

## 1. 通用插件协议 `idekube.plugin.core.v1`

```protobuf
syntax = "proto3";
package idekube.plugin.core.v1;

service PluginInfo {   // 不是扩展点：不声明 extension_point，生成器不为它生成 binding
  rpc Describe(google.protobuf.Empty) returns (PluginDescriptor) { option (idempotent_read) = true; }
  rpc Health(google.protobuf.Empty) returns (HealthStatus) { option (idempotent_read) = true; }
  rpc Shutdown(ShutdownRequest) returns (google.protobuf.Empty);   // 拉起模式下优雅停止
}
message ShutdownRequest {}
message PluginDescriptor {
  string name = 1; string version = 2; string extension_point = 3;
  repeated string interface_versions = 4;     // 语义: "<major>.<minor>"; 核心支持区间在扩展点注册表声明
  string config_json_schema = 5;
  map<string,string> metadata = 6;            // author, homepage, license
  repeated string required_host_capabilities = 7; // 如 "secrets.passthrough"
}
message HealthStatus { enum State { UNKNOWN = 0; HEALTHY = 1; DEGRADED = 2; UNHEALTHY = 3; } State state = 1; string message = 2; map<string,string> details = 3; }
```

握手行（拉起模式 stdout）：`IDEKUBE_PLUGIN|<handshakeVersion=1>|<extensionPoint>|<interfaceVersions,逗号分隔>|<address>`。

gRPC metadata：`x-idekube-plugin-token`（认证）、`x-idekube-request-id`、`traceparent`、`x-idekube-interface-version`（宿主选定版本）。拉起模式下插件令牌由宿主写入插件 stdin 首行，不经环境变量或文件（spec §5）。

方法选项（所有 `idekube.plugin.*.v1` 服务共用，供代码生成器读取）：

```protobuf
extend google.protobuf.MethodOptions {
  // 幂等只读：包装器可对其做有限重试（如 Describe、Health、Stat、ParseContextURL）
  bool idempotent_read = 51001;
  // 可选：该方法的默认截止时间（流式方法为整体截止时间），覆盖扩展点默认值
  google.protobuf.Duration default_deadline = 51002;
  // 0.3.6：长期流（如 WatchInstances、AcquireLeadership）：不设整体截止时间，以空闲/心跳超时判定失效；不计入熔断；不重试
  bool long_lived_stream = 51003;
  google.protobuf.Duration idle_timeout = 51004;     // 0.3.7：取 keepalive_interval 的整数倍（默认 3 倍）
  // 0.3.7（ARCH-046）：长期流必须声明；实现方在无业务消息时按此间隔发送保活消息（如 LeadershipEvent.HELD、WatchInstancesResponse.keepalive）
  google.protobuf.Duration keepalive_interval = 51005;
}
```

服务选项（实现同步，T-BASE-07）：扩展点描述由 proto 给出，生成器据此生成 `<Svc>PointSpec()`。除 `idekube.plugin.core.v1.PluginInfo` 外，每个 `idekube.plugin.*.v1` 服务必须声明，取值按 spec §3 的扩展点表：

```protobuf
extend google.protobuf.ServiceOptions {
  ExtensionPointSpec extension_point = 51006;
}
message ExtensionPointSpec {
  enum Cardinality { CARDINALITY_UNSPECIFIED = 0; ONE = 1; MANY = 2; }
  string name = 1;                                // 如 "identity.provider.v1"（配置 plugins[].extensionPoint）；形如 <a>.<b>.v<N>，版本后缀与 proto 包一致
  Cardinality cardinality = 2;                    // 必填
  google.protobuf.Duration default_timeout = 3;   // 必填，正数：扩展点默认截止时间
  repeated string interface_versions = 4;         // 必填："<major>.<minor>"，核心支持的接口版本
}
// 例：service KeyProvider { option (idekube.plugin.core.v1.extension_point) = { name: "crypto.keyprovider.v1" cardinality: ONE default_timeout { seconds: 5 } interface_versions: ["1.0"] }; ... }
```

代码生成器 `protoc-gen-idekube-plugin`（`scripts/protoc-gen-idekube-plugin`）在以下情况报错并指明服务或方法：缺少 `extension_point` 或其字段不合法；`long_lived_stream` 用于一元或仅客户端流的方法、未声明正的 `keepalive_interval`、同时声明 `default_deadline`，或 `idle_timeout` 不是 `keepalive_interval` 的整数倍；非长期流方法声明 `idle_timeout`/`keepalive_interval`；流式方法声明 `idempotent_read`；任一 Duration 不为正。

## 2. 其他扩展点接口定义位置

| 扩展点 | 定义文档 |
|---|---|
| `identity.provider.v1` | [identity/interfaces.md §4](../identity/interfaces.md) |
| `runtime.provider.v1` | [runtime/interfaces.md §1](../runtime/interfaces.md) |
| `storage.snapshotstore.v1` | [storage/interfaces.md §1](../storage/interfaces.md) |
| `scm.provider.v1` | [scm/interfaces.md §1](../scm/interfaces.md) |
| `audit.sink.v1` / `notify.notifier.v1` | [observability/interfaces.md §2](../observability/interfaces.md) |
| ~~`ide.provider.v1`~~ | 0.6.0 删除（§3） |
| `scheduler.scorer.v1` | 本文档 §4 |
| `crypto.keyprovider.v1` | 本文档 §5 |
| `authz.hook.v1`（P2） | 本文档 §6 |

## 3. ~~`idekube.plugin.ide.v1`~~（0.6.0 删除）

0.6.0（ARCH-095，ADR-0007 补充 0.6.0）：扩展点 `ide.provider.v1` 与 `IDEProvider`、`IDEDescriptor`、`ResolveLaunch`、`LaunchSpec` 删除（ADR-0008 补充 0.3.6：首个发布之前直接删除被取代的契约，ARCH-091 C7）。IDE 由 idekube-container 镜像托管，模板版本的 `ide[]` 声明可用入口，入口种类的展示名与客户端说明来自平台内置目录 `workspace.entryKinds`（workspace spec §6）。

## 4. `idekube.plugin.scheduler.v1`

```protobuf
package idekube.plugin.scheduler.v1;

service Scorer {
  rpc Describe(google.protobuf.Empty) returns (ScorerDescriptor);     // name, weight default
  rpc Score(ScoreRequest) returns (ScoreResponse);                    // candidates[] + workspace/team 上下文 → scores[] (0-100)
}
message ScoreRequest { WorkspaceContext workspace = 1; TeamContext team = 2; repeated PlacementCandidate candidates = 3; }
message PlacementCandidate {   // 0.3.6：由 ClusterCandidate 改名，候选单元为 (Cluster, Shard) 对（ADR-0018 §9）
  string cluster_id = 1; string region = 2; map<string,string> labels = 3; idekube.plugin.runtime.v1.Capacity capacity = 4;
  string shard_id = 5; idekube.plugin.runtime.v1.CapacitySource capacity_source = 6; google.protobuf.Timestamp gateway_last_seen_at = 7; int32 bound_workspaces = 8;
}
message ScoreResponse { map<string, int32> scores = 1; map<string, string> reasons = 2; }   // key = shard_id
```

## 5. `idekube.plugin.crypto.v1`

```protobuf
package idekube.plugin.crypto.v1;

service KeyProvider {   // 信封加密的 KEK 提供者；KEK 不离开提供者
  option (idekube.plugin.core.v1.extension_point) = { name: "crypto.keyprovider.v1" cardinality: ONE default_timeout { seconds: 5 } interface_versions: ["1.0"] };
  rpc Describe(google.protobuf.Empty) returns (KeyProviderDescriptor) { option (idekube.plugin.core.v1.idempotent_read) = true; }
  rpc GenerateDataKey(GenerateDataKeyRequest) returns (DataKey);      // 返回 plaintext DEK + 加密后的 DEK
  rpc Decrypt(DecryptRequest) returns (DecryptResponse);              // 解密 DEK
  rpc Rotate(RotateRequest) returns (RotateResponse);                 // 新 KEK 版本
}
message KeyProviderDescriptor {
  string name = 1;                    // 实现名，如 "file"
  string current_kek_version = 2;     // 包装新 DEK 的 KEK 版本
  repeated string kek_versions = 3;   // Decrypt 接受的全部 KEK 版本；提供者无法枚举时为空
}
message GenerateDataKeyRequest {}
message DataKey {
  bytes plaintext = 1 [(idekube.secret) = true];   // 32 B DEK；宿主用后清零、不持久化
  bytes ciphertext = 2;                            // 被下列 KEK 版本包装的 DEK，对宿主不透明，可持久化
  string kek_version = 3;                          // 由提供者分配，对宿主不透明
}
message DecryptRequest { bytes ciphertext = 1; string kek_version = 2; }
message DecryptResponse { bytes plaintext = 1 [(idekube.secret) = true]; }
message RotateRequest {}
message RotateResponse { string kek_version = 1; }   // 新的当前 KEK 版本；旧版本仍可 Decrypt
```

内置 `file` 实现：KEK 来自 `crypto.keyFile`（即该插件配置 `plugins[].config.keyFile`，绝对路径）（32 B），支持多版本以轮换。密钥文件为普通文件，其他用户无任何权限、组至多可读（如 `0600`、`0640`、`0400`，或以 `fsGroup` 挂载的 K8s Secret 的 `0440`），每个非空且不以 `#` 开头的行是一个 KEK：`<version>:<key>`，`version` 为无前导零的正十进制整数且在文件内唯一，`key` 为 32 B 随机值的标准 base64（带填充）；最高版本包装新 DEK，所列全部版本都可解包。

`Rotate`（0.7.4）：先解析 `keyFile` 的符号链接，使不同别名共享同一锁域，再以稳定锁文件 `target + ".lock"`（`target` 是 `filepath.EvalSymlinks(keyFile)` 得到的规范化目标路径）做跨实例、跨进程的非阻塞独占 `flock`。锁文件必须是 `0600` 的普通文件，拒绝符号链接、非普通文件与不安全权限；释放时关闭文件，**不删除锁文件**，避免等待者与新建文件锁住不同 inode。锁竞争返回 `ABORTED`，本次不改变 KEK，也不在插件内自动重试。取得锁后重新读取磁盘中的全部版本，分配高于当前最大值的新版本，以临时文件 + rename 原子持久化（`0600`）并刷新本实例内存后才返回成功，所有旧版本保留；只锁 Provider 实例 mutex 或会被 rename 替换的密钥文件 inode 不满足此契约。不可写（如挂载的 K8s Secret）时返回 `FAILED_PRECONDITION`，轮换方式为向文件追加更高版本的行并滚动使用它的进程；手工维护须避免与 `Rotate` 并发，或遵守同一稳定锁协议。`Decrypt` 遇到未知版本时重新读取一次密钥文件。

## 6. `idekube.plugin.authz.v1`（P2）

```protobuf
package idekube.plugin.authz.v1;

service AuthorizationHook {
  rpc Evaluate(EvaluateRequest) returns (EvaluateResponse);   // principal, permission, resource, context{ip, time} → ALLOW_PASS | DENY{reason}
}
```
语义：只能追加拒绝，不能授予。

## 7. 宿主侧 Go 接口（注册与包装，ADR-0015）

```go
package plugin // internal/core/plugin；无包级可变状态，无 init()

// S = proto 生成的服务端接口（插件实现）；T = proto 生成的客户端接口（业务代码调用）
type Builtin[S any] struct {
    Name         string
    ConfigSchema []byte                                                   // JSON Schema（必填，自包含，不得引用远程 $ref），Register 时编译、Build 时校验 config
    New          func(ctx context.Context, config json.RawMessage) (S, error) // 宿主依赖由组装层闭包捕获；config 按原始配置选定的有效 schema 分支剔除 x-idekube-secret 字段，机密经每次调用的 config 传入
}

// 由代码生成器为每个 idekube.plugin.*.v1 服务生成，以函数提供，不生成包级变量。
// 生成位置（实现同步，T-BASE-07）：消息包 <go 包名> 的子包 <go 包名>plugin，与 Connect 的 <go 包名>connect 并列，
// 如 internal/gen/idekube/plugin/crypto/v1/cryptov1plugin 中的 cryptov1plugin.NewKeyProviderBinding()、cryptov1plugin.KeyProviderPointSpec()。
// 消息包因此不依赖 internal/core/plugin；binding 子包属于 plugin 层，只供组装层与测试导入（ADR-0020 层次检查，scripts/archcheck）。
type Binding[S, T any] struct {
    Local  func(S) T                                  // 直连适配器：不序列化；一元方法直接调用，流式方法以无缓冲 channel 桥接（背压、遵守 context）
    Remote func(conn grpc.ClientConnInterface) T      // 外部插件的 gRPC 客户端
    Wrap   func(inner T, inv *Invoker) T              // 装饰器：T 的每个方法都经 inv（截止时间/熔断/指标/trace/只读重试/长期流语义）
}

type Point[S, T any] struct{ /* 扩展点描述、binding、builtins 表、构建后实例表；Build 后只读 */ }

func NewPoint[S, T any](spec ExtensionPointSpec, b Binding[S, T], inv InvokerFactory) *Point[S, T]

func (p *Point[S, T]) Register(b Builtin[S]) error                     // 重名 → ErrDuplicatePlugin；Build 之后 → ErrPointSealed；缺名称/构造函数/schema 或 schema 无效 → error
func (p *Point[S, T]) Build(ctx context.Context, configs []PluginConfig) error // 先校验全部条目（错误合并返回），再实例化 enabled 插件：builtin → New → Local → Wrap；external → 当前返回 ErrPluginUnavailable（T-PLG-02 实现握手 → Remote → Wrap）；Build 无论成败都封存 Point
func (p *Point[S, T]) Validate(configs []PluginConfig) error           // 与 Build 相同的校验（错误相同），不构造插件、不封存 Point；config validate 离线使用
func (p *Point[S, T]) Get(name string) (T, error)                     // 只返回已包装实例；未启用 → ErrPluginNotFound；可选插件构造失败 → ErrPluginUnavailable（含原因）
func (p *Point[S, T]) All() map[string]T                               // 基数 MANY
func (p *Point[S, T]) One() (T, error)                                 // 基数 ONE；可用实例数 ≠ 1 → ErrCardinality

type ExtensionPointSpec struct {   // 由 proto 服务选项 extension_point 生成（§1）
    Name              string        // 如 "identity.provider.v1"
    Cardinality       Cardinality   // ONE | MANY
    DefaultTimeout    time.Duration
    InterfaceVersions []string      // 核心支持的接口版本
}
// 0.3.9（ARCH-066）：宿主侧值类型
type Cardinality int
const (
    CardinalityOne Cardinality = iota + 1
    CardinalityMany
)
type PluginMode string
const (
    PluginModeBuiltin  PluginMode = "builtin"
    PluginModeExternal PluginMode = "external"
)
type PluginConfig struct {   // 主配置 plugins: 段的一项（FR-PLG-004；实现同步：按 spec §7 的配置形态，与 internal/config 的 PluginConfig 一一对应）
    Index          int              // 在 plugins 列表中的位置，错误路径写作 plugins[Index]
    Path           string           // 非空时取代 plugins[Index] 作为错误路径，用于在其他位置配置的条目（如 observability.audit.sinks[i]）
    Name           string
    Type           string           // 内置实现名；空 = Name
    ExtensionPoint string
    Mode           PluginMode
    Enabled        bool
    Required       bool             // 必需插件构造失败 → Build 失败；可选插件 → 降级（Get 返回 ErrPluginUnavailable）
    Timeout        time.Duration    // 正数时覆盖扩展点默认截止时间
    External       ExternalPluginConfig // {Command []string; Endpoint string; TLS PluginTLSConfig{CAFile, CertFile, KeyFile}; StartupTimeout}
    Config         json.RawMessage  // 按插件 schema 校验，错误路径 plugins[i].config.<path>（AC-PLG-004）
}

// 方法描述由生成器按 §1 的方法选项写入装饰器
type MethodClass int
const (
    MethodUnary MethodClass = iota + 1
    MethodBoundedStream    // 整体截止时间，计入熔断，不重试
    MethodLongLivedStream  // 无整体截止时间，空闲超时，不计入熔断也不受熔断阻挡，不重试；任何结束（含插件正常关闭）都以错误交给调用方
)
type MethodSpec struct {
    FullName          string          // gRPC 方法路径，如 "/idekube.plugin.crypto.v1.KeyProvider/Decrypt"
    Class             MethodClass
    IdempotentRead    bool
    DefaultDeadline, IdleTimeout, KeepaliveInterval time.Duration
}

type Invoker struct { /* 每个已构建插件实例一个：截止时间、熔断、指标、trace、只读重试与长期流语义（INV-PLG-002，ADR-0015） */ }
type InvokerFactory interface {
    For(point ExtensionPointSpec, plugin PluginConfig) *Invoker   // 实现同步：接收配置条目以取得 Timeout
}
// 截止时间优先级：方法 default_deadline > 条目 Timeout > 扩展点 DefaultTimeout；长期流空闲超时 = idle_timeout，未声明时 = IdleTimeoutMultiplier × keepalive_interval
type InvokerOptions struct {
    BreakerFailureThreshold int           // 默认 5：连续失败次数（DEADLINE_EXCEEDED、UNAVAILABLE、INTERNAL、DATA_LOSS 与映射后的未知错误；调用方自己的取消/截止不计）
    BreakerOpenDuration     time.Duration // 默认 30 s，之后半开放行一个探测
    ReadRetries             int           // 默认 2：idempotent_read 方法在 UNAVAILABLE/DEADLINE_EXCEEDED 后的重试次数
    IdleTimeoutMultiplier   int           // 默认 3
}
func DefaultInvokerOptions() InvokerOptions
func NewInvokerFactory(registerer prometheus.Registerer, tracerProvider trace.TracerProvider, logger *slog.Logger, options InvokerOptions) (InvokerFactory, error)

// 生成的装饰器与直连适配器调用的函数（业务代码不直接使用）
func InvokeUnary[Req, Res any](ctx context.Context, inv *Invoker, method MethodSpec, req *Req, opts []grpc.CallOption, call func(context.Context, *Req, ...grpc.CallOption) (*Res, error)) (*Res, error)
func InvokeServerStream[Req, Res any](ctx context.Context, inv *Invoker, method MethodSpec, req *Req, opts []grpc.CallOption, open func(context.Context, *Req, ...grpc.CallOption) (grpc.ServerStreamingClient[Res], error)) (grpc.ServerStreamingClient[Res], error)
func InvokeClientStream[Req, Res any](ctx context.Context, inv *Invoker, method MethodSpec, opts []grpc.CallOption, open func(context.Context, ...grpc.CallOption) (grpc.ClientStreamingClient[Req, Res], error)) (grpc.ClientStreamingClient[Req, Res], error)
func InvokeBidiStream[Req, Res any](ctx context.Context, inv *Invoker, method MethodSpec, opts []grpc.CallOption, open func(context.Context, ...grpc.CallOption) (grpc.BidiStreamingClient[Req, Res], error)) (grpc.BidiStreamingClient[Req, Res], error)
func LocalServerStream[Req, Res any](ctx context.Context, req *Req, handler func(*Req, grpc.ServerStreamingServer[Res]) error) grpc.ServerStreamingClient[Res]
func LocalClientStream[Req, Res any](ctx context.Context, handler func(grpc.ClientStreamingServer[Req, Res]) error) grpc.ClientStreamingClient[Req, Res]
func LocalBidiStream[Req, Res any](ctx context.Context, handler func(grpc.BidiStreamingServer[Req, Res]) error) grpc.BidiStreamingClient[Req, Res]

// 错误值（§9 的原因码由 Reason(err) 给出；调用期错误为 gRPC status + ErrorDetail{reason, domain: "idekube"}）
var ErrDuplicatePlugin, ErrPointSealed, ErrNotRegistered, ErrConfigInvalid, ErrCardinality, ErrPluginNotFound, ErrPluginUnavailable error
func Reason(err error) string   // PLUGIN_DUPLICATE、PLUGIN_POINT_SEALED、PLUGIN_NOT_REGISTERED、PLUGIN_CONFIG_INVALID、PLUGIN_CARDINALITY_VIOLATION、PLUGIN_UNAVAILABLE、PLUGIN_TIMEOUT、PLUGIN_CIRCUIT_OPEN 或 ""
```

调用期错误：超时（含长期流空闲超时）→ `DEADLINE_EXCEEDED` + `PLUGIN_TIMEOUT`；熔断打开 → `UNAVAILABLE` + `PLUGIN_CIRCUIT_OPEN`；非 status 错误或 `UNKNOWN` → `UNAVAILABLE` + `PLUGIN_UNAVAILABLE`（`errors.Is` 仍可取到原错误）；其余 status 原样返回。指标的 `method` 标签为 gRPC 方法路径，`outcome` ∈ `ok | error | timeout | idle_timeout | canceled | circuit_open`。

组装示例（`internal/server`，示意；同一进程的所有 Point 只在组装层聚合）：

```go
type plugins struct {
    identity *plugin.Point[identityv1.IdentityProviderServer, identityv1.IdentityProviderClient]
    scm      *plugin.Point[scmv1.SCMProviderServer, scmv1.SCMProviderClient]
    // keyProvider, authzHook ...
}

func assemblePlugins(ctx context.Context, config Config, deps hostDeps) (*plugins, error) {
    p := &plugins{identity: plugin.NewPoint(identityv1plugin.IdentityProviderPointSpec(), identityv1plugin.NewIdentityProviderBinding(), deps.invokers)} // 生成的函数，非包级变量
    if err := p.identity.Register(plugin.Builtin[identityv1.IdentityProviderServer]{Name: "oidc", ConfigSchema: oidc.Schema(), New: oidc.New}); err != nil {
        return nil, err
    }
    // local, github, ... 同理；随后 Build 并把 p.identity 注入 iam.NewService(...)
    return p, p.identity.Build(ctx, config.Plugins.For("identity.provider.v1"))
}
```

约束：`internal/core/**` 不得 import `plugins/**`（depguard，INV-PLG-001）；golangci-lint 启用 `gochecknoinits`，`make arch-check` 禁止对 `plugins/**` 的空白导入并检查模块层次（含生成层与 binding 子包）；测试自行 `NewPoint` 并只注册 fake。

## 8. 管理 API `idekube.plugin.v1`（只读，perm: plugin.read，FR-TEN-020）

```protobuf
service PluginAdminService {
  rpc ListPlugins(google.protobuf.Empty) returns (ListPluginsResponse);   // perm: plugin.read ; name, extensionPoint, mode, state, version, health, host(server/controller/agent:<shardId>)
  rpc GetPlugin(GetPluginRequest) returns (PluginStatus);   // perm: plugin.read
}
```
REST：`GET /api/v1/admin/plugins`。

## 9. 错误码

`PLUGIN_INCOMPATIBLE`, `PLUGIN_UNAVAILABLE`, `PLUGIN_TIMEOUT`, `PLUGIN_CIRCUIT_OPEN`, `PLUGIN_CONFIG_INVALID`, `PLUGIN_EXTENSION_POINT_UNKNOWN`, `PLUGIN_CARDINALITY_VIOLATION`, `PLUGIN_NOT_REGISTERED`, `PLUGIN_DUPLICATE`, `PLUGIN_POINT_SEALED`.
