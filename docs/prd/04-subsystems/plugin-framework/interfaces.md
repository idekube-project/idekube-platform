# 子系统接口：插件框架（plugin-framework）

| 项目 | 值 |
|---|---|
| 标题 | plugin-framework 子系统接口 |
| 状态 | Stable |
| 版本 | 0.6.6 |
| 最后更新 | 2026-10-18 |
| 上游依赖 | [spec.md](spec.md), [ADR-0007](../../03-architecture/adr/ADR-0007-plugin-mechanism.md), [ADR-0015](../../03-architecture/adr/ADR-0015-plugin-registration-and-call-wrapping.md) |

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

service PluginInfo {
  rpc Describe(google.protobuf.Empty) returns (PluginDescriptor);
  rpc Health(google.protobuf.Empty) returns (HealthStatus);
  rpc Shutdown(ShutdownRequest) returns (google.protobuf.Empty);   // 拉起模式下优雅停止
}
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
  rpc Describe(google.protobuf.Empty) returns (KeyProviderDescriptor);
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

内置 `file` 实现：KEK 来自 `crypto.keyFile`（即该插件配置 `plugins[].config.keyFile`，绝对路径）（32 B），支持多版本以轮换。密钥文件为普通文件，其他用户无任何权限、组至多可读（如 `0600`、`0640`、`0400`，或以 `fsGroup` 挂载的 K8s Secret 的 `0440`），每个非空且不以 `#` 开头的行是一个 KEK：`<version>:<key>`，`version` 为无前导零的正十进制整数且在文件内唯一，`key` 为 32 B 随机值的标准 base64（带填充）；最高版本包装新 DEK，所列全部版本都可解包。`Rotate`：文件可写时以临时文件 + rename 原子地追加下一个版本（`0600`）；不可写（如挂载的 K8s Secret）时返回 `FAILED_PRECONDITION`，轮换方式为向文件追加更高版本的行并滚动使用它的进程。`Decrypt` 遇到未知版本时重新读取一次密钥文件。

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
    ConfigSchema []byte                                                   // JSON Schema，Build 时校验 config
    New          func(ctx context.Context, config json.RawMessage) (S, error) // 宿主依赖由组装层闭包捕获；config 已剔除 schema 中标记为 x-idekube-secret 的字段，机密经每次调用的 config 传入（0.3.8）
}

// 由代码生成器为每个 idekube.plugin.*.v1 服务生成（internal/gen/...，以 New<Svc>Binding() / <Svc>PointSpec() 函数提供，不生成包级变量）
type Binding[S, T any] struct {
    Local  func(S) T                                  // 直连适配器：不序列化；流式方法以有界 channel 桥接
    Remote func(conn grpc.ClientConnInterface) T      // 外部插件的 gRPC 客户端
    Wrap   func(inner T, inv *Invoker) T              // 装饰器：T 的每个方法都经 inv（截止时间/熔断/指标/traceparent/只读重试）
}

type Point[S, T any] struct{ /* 扩展点描述、binding、builtins 表、构建后实例表；Build 后只读 */ }

func NewPoint[S, T any](spec ExtensionPointSpec, b Binding[S, T], inv InvokerFactory) *Point[S, T]

func (p *Point[S, T]) Register(b Builtin[S]) error                     // 重名 → ErrDuplicatePlugin；Build 之后 → ErrPointSealed
func (p *Point[S, T]) Build(ctx context.Context, configs []PluginConfig) error // 按配置实例化 enabled 插件：builtin → New → Local → Wrap；external → 握手 → Remote → Wrap
func (p *Point[S, T]) Get(name string) (T, error)                     // 只返回已包装实例；未启用 → ErrPluginNotFound
func (p *Point[S, T]) All() map[string]T                               // 基数 MANY
func (p *Point[S, T]) One() (T, error)                                 // 基数 ONE；启用数 ≠ 1 → ErrCardinality

type ExtensionPointSpec struct {
    Name              string        // 如 "identity.provider.v1"
    Cardinality       Cardinality   // ONE | MANY
    DefaultTimeout    time.Duration
    InterfaceVersions []string      // 核心支持的接口版本区间
}
// 0.3.9（ARCH-066）：宿主侧值类型
type Cardinality int
const (
    CardinalityOne Cardinality = iota + 1
    CardinalityMany
)
type PluginConfig struct {   // 主配置 plugins: 段的一项（FR-PLG-004）
    Name, Type, ExtensionPoint string
    Mode                       string           // builtin | external
    Endpoint                   string           // external 时
    Enabled                    bool
    Config                     json.RawMessage  // 已按 schema 校验；标记 x-idekube-secret 的字段已剔除，机密逐次调用传入
}
type Invoker struct { /* 每个已构建插件实例一个：截止时间、熔断、指标、traceparent、只读重试与长期流语义（INV-PLG-002，ADR-0015） */ }
type InvokerFactory interface {
    For(point ExtensionPointSpec, pluginName string) *Invoker
}
```

组装示例（`internal/server`，示意；同一进程的所有 Point 只在组装层聚合）：

```go
type plugins struct {
    identity *plugin.Point[identityv1.IdentityProviderServer, identityv1.IdentityProviderClient]
    scm      *plugin.Point[scmv1.SCMProviderServer, scmv1.SCMProviderClient]
    // ide, keyProvider, authzHook ...
}

func assemblePlugins(ctx context.Context, config Config, deps hostDeps) (*plugins, error) {
    p := &plugins{identity: plugin.NewPoint(identityv1.IdentityProviderPointSpec(), identityv1.NewIdentityProviderBinding(), deps.invokers)} // 生成的函数，非包级变量
    if err := p.identity.Register(plugin.Builtin[identityv1.IdentityProviderServer]{Name: "oidc", ConfigSchema: oidc.Schema, New: oidc.New}); err != nil {
        return nil, err
    }
    // local, github, ... 同理；随后 Build 并把 p.identity 注入 iam.NewService(...)
    return p, p.identity.Build(ctx, config.Plugins.For("identity.provider.v1"))
}
```

约束：`internal/core/**` 不得 import `plugins/**`（depguard，INV-PLG-001）；golangci-lint 启用 `gochecknoinits` 并禁止对 `plugins/**` 的空白导入；测试自行 `NewPoint` 并只注册 fake。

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
