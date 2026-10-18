# ADR-0007：插件机制

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed；0.3.6 补充：宿主分配统一（server 宿主 snapshotstore；supervisor 不宿主插件）；**0.6.0 补充：扩展点 `ide.provider.v1` 删除**（ARCH-095），IDE 入口种类改为平台内置目录，见文末 |
| 日期 | 2026-10-10 |
| 关联需求 | FR-PLG-001~006, G-006, INV-PLG-001~003, UC-017 |

## 背景

系统要求高度模块化可插拔（身份、运行时、存储、SCM、审计 Sink、通知、IDE、调度打分、密钥）。需决定插件的加载与通信机制。

## 决策驱动因素

1. 核心编译不依赖具体实现（INV-PLG-001）。
2. 语言无关（企业可能用 Python/Java 写内部 Provider）。
3. 稳定性：插件崩溃不拖垮核心（INV-PLG-002）。
4. 简单路径：常用实现（OIDC、K8s、S3、GitHub）应开箱即用、零额外进程。
5. 气隙与安全：插件分发可审计。

## 备选方案

| 方案 | 评估 |
|---|---|
| O1 Go `plugin` 包（.so 动态加载） | 需要完全一致的编译器/依赖版本；不支持 Windows/静态链接；社区普遍放弃 |
| O2 WASM（wazero 等） | 沙箱好、语言无关；但网络/文件 IO 能力受限（LDAP 连接、K8s client 难以在 WASM 内）；生态不成熟 |
| O3 仅 in-process 内置（编译期 build tags） | 最简单；但加新插件需重新编译核心，违反 G-006 对异构环境的要求 |
| O4 仅外部 gRPC 进程 | 语言无关、隔离好；但常用实现也要多进程，开箱体验差 |
| O5（选定）O3 + O4 双模：内置插件通过注册表（接口）接入；外部插件通过 gRPC（hashicorp/go-plugin 风格 handshake，Unix socket 或 TCP+mTLS）接入；两者实现**同一组 protobuf 定义的接口** | 兼顾开箱体验与可扩展；接口单一真相（proto） |

## 决策

1. **O5 双模**。每个扩展点以 protobuf service 定义（`idekube.plugin.<ep>.v1`）；内置实现与外部实现都实现同一 proto 生成的接口；内置实现以 Go 直接调用（无序列化），外部通过 gRPC。
2. **宿主**：server 宿主 identity/scm/ide 注册/keyprovider；controller 宿主 audit sink/notifier/scheduler scorer/snapshotstore 元数据；agent 宿主 runtime provider/snapshotstore 数据面。
3. **Handshake**：外部插件启动后在 stdout 输出一行 `IDEKUBE_PLUGIN|<protocolVersion>|<extensionPoint>|<interfaceVersions>|<address>`（宿主拉起模式），或宿主按配置 `endpoint` 主动连接（sidecar 模式）；随后调用 `PluginInfo.Describe` 协商版本。
4. **配置**：主配置 `plugins:` 列表（FR-PLG-004）；插件提供 `GetConfigSchema` 返回 JSON Schema 用于校验。
5. **隔离**：所有插件调用带超时（默认 10 s，Provider 长操作使用异步事件）；熔断器；健康检查 30 s；插件 `UNHEALTHY` 时对应功能降级（如 IdP 隐藏入口）。
6. **SDK**：Go SDK（`pkg/plugin/sdk`）提供服务骨架、handshake、健康检查、日志/trace 注入；一致性测试套件（`conformance/`）对 runtime 与 identity 扩展点强制。
7. 禁止 O1；O2 在 P3 之后视生态成熟度评估用于 `authz.hook` 等轻量钩子。

## 后果

- 正面：开箱即用（内置）与异构扩展（外部）兼得；接口由 proto 单一定义，不会出现 Go 接口与 gRPC 接口漂移；插件崩溃被隔离。
- 负面：双模增加一层适配代码（生成器可缓解）；外部插件的部署/升级需要文档与 Helm 支持；proto 演进需遵守兼容规则（只加字段、新增版本服务）。

## 补充（0.3.0）：identity 插件的第二宿主

依据 [ADR-0013](ADR-0013-idp-one-way-sync.md)，IdP 目录同步作为全局任务在持有 `global_lease` 的 controller 中执行，因此 controller 也加载 `identity.provider.v1` 插件，但只调用 `Describe`、`Health` 与新增的可选 RPC `ListDirectory`；登录流程仍只由 server 宿主。决策第 2 条的其余宿主分配不变。

## 补充（0.3.1）：注册方式与包装范围

依据用户 2026-10-10 裁决与 [ADR-0015](ADR-0015-plugin-registration-and-call-wrapping.md)：内置插件由各进程的组装层显式注册（不用 `init()` 自注册或空白 import）；决策第 5 条的超时与熔断经 proto 生成的装饰器对内置与外部插件一视同仁地施加，业务代码只能获得包装后的实例。决策第 1 条"内置实现以 Go 直接调用（无序列化）"保持不变：直连适配器同样不序列化。

## 补充（0.3.6）：宿主分配统一

上游：评审发现 ARCH-038。决策 2 的宿主分配以下表为准（architecture §7、plugin-framework spec §3 同步）：

| 扩展点 | 宿主 |
|---|---|
| `storage.snapshotstore.v1` | server（`CreateSnapshotStore`/`TestSnapshotStore` 的配置校验与健康检查）、controller（元数据与 GC）、agent（数据面与预签名） |
| `ide.provider.v1` | server（注册，并在启动工作空间时调用 `ResolveLaunch` 得到 `LaunchSpec`，经 InstanceSpec 下发）；supervisor **不宿主任何插件**，只执行下发的 `LaunchSpec` |

其余宿主分配不变（含 0.3.0 补充的 controller 对 `identity.provider.v1` 目录方法的宿主）。组装层清单（ADR-0015）因此只涉及 `internal/{server,controller,gateway,agent}/`。

## 补充（0.6.0）：删除扩展点 `ide.provider.v1`

- 0.5.0 起工作空间只运行 idekube-container 镜像（ADR-0023），IDE 由镜像自身提供、经模板版本的 `ide[]` 声明入口（ADR-0025）；`ide.provider.v1` 只剩"返回入口种类、展示名与客户端说明"的描述功能，外部插件也无法单独新增 IDE（必须先有提供该服务的镜像与模板），属于过度设计（ARCH-095）。
- 决策：删除扩展点 `ide.provider.v1` 与 `ResolveLaunch`/`LaunchSpec`；入口种类（`vscode-web`、`jupyter`、`desktop`、`terminal`、`jetbrains-gateway`）为平台内置目录（配置注册表 `workspace.entryKinds`，含展示名与客户端说明），FR-WS-015 的"IDE 目录"即该目录。
- 恢复条件：出现"不经模板也能新增入口种类"的真实需求时以新 ADR 重新引入。
- 决策 1 的宿主分配表中 `ide.provider.v1` 一行作废；supervisor 仍不宿主任何插件。
