# 子系统接口：插件框架（plugin-framework）

| 项目 | 值 |
|---|---|
| 标题 | plugin-framework 子系统接口 |
| 状态 | Draft |
| 版本 | 0.2.0 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [spec.md](spec.md), [ADR-0007](../../03-architecture/adr/ADR-0007-plugin-mechanism.md) |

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

gRPC metadata：`x-idekube-plugin-token`（认证）、`x-idekube-request-id`、`traceparent`、`x-idekube-interface-version`（宿主选定版本）。

## 2. 其他扩展点接口定义位置

| 扩展点 | 定义文档 |
|---|---|
| `identity.provider.v1` | [identity/interfaces.md §4](../identity/interfaces.md) |
| `runtime.provider.v1` | [runtime/interfaces.md §1](../runtime/interfaces.md) |
| `storage.snapshotstore.v1` | [storage/interfaces.md §1](../storage/interfaces.md) |
| `scm.provider.v1` | [scm/interfaces.md §1](../scm/interfaces.md) |
| `audit.sink.v1` / `notify.notifier.v1` | [observability/interfaces.md §2](../observability/interfaces.md) |
| `ide.provider.v1` | 本文档 §3 |
| `scheduler.scorer.v1` | 本文档 §4 |
| `crypto.keyprovider.v1` | 本文档 §5 |
| `authz.hook.v1`（P2） | 本文档 §6 |

## 3. `idekube.plugin.ide.v1`

```protobuf
service IDEProvider {
  rpc Describe(google.protobuf.Empty) returns (IDEDescriptor);
  rpc ResolveLaunch(ResolveLaunchRequest) returns (LaunchSpec);   // 输入: workspace config (vscode.extensions 等), class → 输出镜像/命令/探针
}
message IDEDescriptor { string id = 1; string display_name = 2; IDEKind kind = 3; string default_image = 4; int32 default_port = 5; bool supports_web = 6; bool supports_desktop_gateway = 7; }
enum IDEKind { IDE_KIND_UNSPECIFIED = 0; WEB = 1; DESKTOP_GATEWAY = 2; NONE = 3; }
message LaunchSpec { string image = 1; repeated string command = 2; repeated string args = 3; map<string,string> env = 4; int32 port = 5; Probe readiness = 6; repeated string pre_install = 7; /* 扩展安装命令 */ }
```

## 4. `idekube.plugin.scheduler.v1`

```protobuf
service Scorer {
  rpc Describe(google.protobuf.Empty) returns (ScorerDescriptor);     // name, weight default
  rpc Score(ScoreRequest) returns (ScoreResponse);                    // candidates[] + workspace/team 上下文 → scores[] (0-100)
}
message ScoreRequest { WorkspaceContext workspace = 1; TeamContext team = 2; repeated ClusterCandidate candidates = 3; }
message ClusterCandidate { string cluster_id = 1; string region = 2; map<string,string> labels = 3; Capacity capacity = 4; }
message ScoreResponse { map<string, int32> scores = 1; map<string, string> reasons = 2; }
```

## 5. `idekube.plugin.crypto.v1`

```protobuf
service KeyProvider {   // 信封加密的 KEK 提供者
  rpc Describe(google.protobuf.Empty) returns (KeyProviderDescriptor);
  rpc GenerateDataKey(GenerateDataKeyRequest) returns (DataKey);      // 返回 plaintext DEK + 加密后的 DEK
  rpc Decrypt(DecryptRequest) returns (DecryptResponse);              // 解密 DEK
  rpc Rotate(RotateRequest) returns (RotateResponse);                 // 新 KEK 版本
}
```

内置 `file` 实现：KEK 来自 `crypto.keyFile`（32 B），支持多版本以轮换。

## 6. `idekube.plugin.authz.v1`（P2）

```protobuf
service AuthorizationHook {
  rpc Evaluate(EvaluateRequest) returns (EvaluateResponse);   // principal, permission, resource, context{ip, time} → ALLOW_PASS | DENY{reason}
}
```
语义：只能追加拒绝，不能授予。

## 7. 宿主侧 Go 接口（内置插件注册）

```go
// 内置插件在 init() 中注册
func Register[T any](ep ExtensionPoint, name string, factory func(cfg json.RawMessage) (T, error))

// 子系统获取
func Get[T any](ep ExtensionPoint, name string) (T, error)
func All[T any](ep ExtensionPoint) map[string]T          // MANY
func One[T any](ep ExtensionPoint) (T, error)            // ONE

// 调用包装 (自动用于 external, 内置可选)
func Call[Req, Resp any](ctx, plugin Handle, method string, fn func(ctx) (Resp, error)) (Resp, error)
```

构建约束：`internal/core/**` 禁止 import `plugins/**`（CI 用 depguard 检查，INV-PLG-001）。

## 8. 管理 API `idekube.plugin.v1`（platform-admin 只读）

```protobuf
service PluginAdminService {
  rpc ListPlugins(google.protobuf.Empty) returns (ListPluginsResponse);   // name, extensionPoint, mode, state, version, health, host(server/controller/agent:<clusterId>)
  rpc GetPlugin(GetPluginRequest) returns (PluginStatus);
}
```
REST：`GET /api/v1/admin/plugins`。

## 9. 错误码

`PLUGIN_INCOMPATIBLE`, `PLUGIN_UNAVAILABLE`, `PLUGIN_TIMEOUT`, `PLUGIN_CIRCUIT_OPEN`, `PLUGIN_CONFIG_INVALID`, `PLUGIN_EXTENSION_POINT_UNKNOWN`, `PLUGIN_CARDINALITY_VIOLATION`.
