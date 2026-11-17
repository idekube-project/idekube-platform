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

## 补充（0.7.4）：配置 schema 的机密标记与动态引用边界

上游：MS-00 复审已复现组合 schema 与动态引用覆盖中的机密字段进入 `Builtin.New`；所有者 2026-11-02 授权本 session 的架构取舍。本补充只追加，补足决策 4 的 JSON Schema 契约。

1. `x-idekube-secret` 由现有 JSON Schema 编译器的扩展机制保留为 schema 元数据，在适用的对象/数组 schema、组合、条件与静态 `$ref` 引用中一致执行；构造内置插件前剔除相应值，校验失败的错误也不得输出机密值。不能仅按源 JSON 的 `properties` 路径或片段位置寻找标记，`$anchor` 与嵌套 `$id` 不应使标记失效。
2. 当前支持静态 `$ref`（含静态递归）、组合 `allOf` / `anyOf` / `oneOf`、条件 `if` / `then` / `else` 与依赖 schema。`$dynamicRef` / `$recursiveRef` 的运行时绑定保密语义尚未实现，因此 schema 节点出现这两个关键字时在注册/编译阶段返回 error，`Builtin.New` 不执行；配置中与关键字同名的普通属性不是 schema 关键字，不能因此被拒绝。
3. 取舍：拒绝“按静态引用目标近似解释动态绑定”，因为已确认会漏掉覆盖目标的机密标记；拒绝默许编译器忽略未知扩展，因为校验成功不能证明构造配置不含机密。采用已有编译器扩展且对未支持的动态语义 fail-closed，不新增依赖。若未来需要动态引用，须先实现并验证动态作用域下的机密标记传播，再以 ADR 修订此限制。

4. **ARCH-115 复审补充**：`if` 选择器中的显式机密标记不论条件是否匹配都传播到构造配置与诊断保护，覆盖选择器根值、属性和嵌套条件。保密扫描本身不改变标准已求值判定；`unevaluatedProperties` / `unevaluatedItems` 按原配置的标准求值结果决定适用位置。不能把“为保护机密遍历过选择器”当作“标准求值已覆盖相应属性/项”，也不能先剔除机密再决定 Then/Else 分支。

5. **旧 draft 的引用同级子 schema**：2019-09 之前的 draft 会忽略 `$ref` 的其他标准关键字，见 [JSON Schema 官方的 `$ref` 说明](https://json-schema.org/understanding-json-schema/structuring#ref)。若这些被忽略的同级关键字会应用子 schema（如 `properties`、`items`、`allOf`），其中的机密标记可能不进入编译元数据。当前对这种形态在注册/编译阶段 fail-closed，提示移到引用外的 `allOf`；直接同级的 `x-idekube-secret` 仍由平台扩展保留，`definitions` 等非应用关键字可保留，现代 draft 的静态引用同级 schema 按标准处理。取舍为拒绝含糊输入，不为旧 draft 自定义重解释其忽略语义；此限制无需新依赖。

受影响工件：plugin-framework spec §7 与 interfaces、AC-PLG-004、traceability §5.24；MS-00 验证框架原语，外部插件交付范围仍为 MS-02。

## 补充（0.7.4）：file KeyProvider 的轮换必须跨实例串行

上游：MS-00 复审已确认 8 个独立 `file` Provider 并发轮换全部返回 KEK 版本 2，最后只保留其中一个版本 2 的密钥，其他已确认的 DEK 在重启后不能解包；所有者 2026-11-02 授权本 session 的架构取舍。本补充只追加，补足 KeyProvider 的“旧版本仍可解包”契约。

决策：`file.Rotate` 在稳定派生路径 `target + ".lock"`（`target` 是 `filepath.EvalSymlinks(keyFile)` 得到的规范化目标路径）上取得跨进程的非阻塞独占 `flock`；锁文件为 `0600` 普通文件，拒绝符号链接、非普通文件与不安全权限，关闭后不删除。持锁期间重新读取当前文件的全部 KEK，按最大版本分配新版本、原子持久化并刷新内存后才确认成功；所有旧 KEK 保留。锁忙以 `ABORTED` 明确失败，不在插件内部重试；只读或无法安全维护密钥/锁文件时返回 `FAILED_PRECONDITION`。人工维护应与轮换隔离或遵守同一锁协议。

取舍：实例 mutex 不能协调多个实例或进程；直接锁密钥文件 inode 会因原子 rename 换 inode 而让后续调用绕过旧锁；删除锁文件也会拆分锁域。稳定派生锁文件避免这些交错，新增一个与 KEK 同目录、由部署者管理的本地文件，不增加配置键或第三方依赖。分布式锁或数据库 CAS 会给 file Provider 引入额外依赖与故障域，本次不采用。只读 Secret 挂载继续使用手工追加高版本并滚动更新的既有路径。

验收：AC-NFR-SEC-002 的 MS-00 file 原语部分覆盖独立实例及进程并发、成功版本唯一、旧 KEK 保留、重启后全部已确认 DEK 可解包、锁文件安全检查与只读失败；不以单实例 goroutine 测试替代跨进程证据。
