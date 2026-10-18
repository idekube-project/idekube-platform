# 约束与假设

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 约束与假设 |
| 状态 | Stable |
| 版本 | 0.6.6 |
| 最后更新 | 2026-10-18 |
| 上游依赖 | [vision.md](vision.md), [goals.md](goals.md) |

> 0.6.3 变更（所有者 2026-10-17 裁决 3，ADR-0035）：C-006 的影响列与 C-004 + C-006 推论更新——运行时侧只有 Agent 向外拨号连接控制面，Gateway 只连接本 Shard 的 Agent。
> 0.6.1 变更（所有者裁决 10~12）：C-006 的影响列与 C-004 + C-006 推论改写——Agent 与 Gateway 都只向外拨号连接控制面，Gateway 部署在其 Shard 所在集群内，用户到 Gateway 的入站路径由部署方提供，tunnel 模式删除（ADR-0031）；C-007 推论补充；A-018 的关联更新（OQ-066 已关闭）。
> 0.6.0 变更（所有者 2026-10-21 裁决 1/6/7）：C-001 登记所有者批准引入的新依赖及其许可证（裁决 6）；A-015 补充平台依赖的镜像行为（`IDEKUBE_INIT_HOME`、`sshd_config.d`）与契约扩展 C12 尚未提供的事实；A-017 改为"部署方声明"；新增 A-018（数据库身份函数可执行）、A-019（Envoy 按请求的上游 SNI 与 SAN 校验）。
> 0.5.0 变更（所有者 issue #1、#2、#5，2026-10-16）：C-005 明确为"不使用任何 CRD"（ADR-0022，OQ-053 的 CRD 部分 decided）；C-003 的安全基线改为工作空间主容器 PSS `baseline`、平台组件 `restricted`（ADR-0023）；A-004 确认；A-006 改写（JetBrains 经 SSH）；A-007 被 ADR-0023/0024 取代；新增 A-015（idekube-container 契约稳定）、A-016（K8s 原生 sidecar 与最低版本）、A-017（etcd 静态加密）。

## 1. 约束（Constraints）

约束是来自外部、不可协商（或协商成本极高）的限制。

### 1.1 许可与开源

| ID | 约束 | 来源 | 影响 |
|---|---|---|---|
| C-001 | 项目以 OSI 认可的开源许可证发布，许可证为 **Apache-2.0**（0.3.0：原假设 A-001 经用户确认并入本约束） | 用户："开源版本的 Ona"；用户 2026-10-10 裁决 OQ-005 | 不得引入许可不兼容的依赖（如 AGPL 库在 Apache-2.0 项目中需评估）；不得抄袭 Gitpod 商业源码（其早期代码为 AGPL，后期为专有）；**已批准的新依赖（所有者 2026-10-21 裁决 6，登记于 implementation-plan §6.1）**：Envoy 官方镜像（Apache-2.0）、go-control-plane（xDS 的 Go 实现，Apache-2.0）、Envoy 动态模块 Go SDK（Apache-2.0；0.6.0 起会话守卫移入 Supervisor，暂不引入）、supervisor 镜像中的 git 客户端（GPL-2.0-only，作为独立可执行文件在镜像中以子进程调用、不与平台代码链接，属于聚合分发 [Assumption：许可证扫描确认，发布镜像时随附 git 的源码获取方式，验证方式为 T-BASE 的许可证检查]） |
| C-002 | 核心功能（SSO、多 Team、审计、多集群）不得被"开源核心 + 付费企业版"模式切割 | 愿景 P2 痛点 | 所有 goals.md 中的目标都在开源范围内 |

### 1.2 部署环境异构

| ID | 约束 | 来源 | 影响 |
|---|---|---|---|
| C-003 | 目标部署环境包括：公有云托管 K8s（EKS/GKE/AKS/ACK）、私有 K8s（RKE2、k3s 等）、单机 Docker、气隙网络。**OpenShift 不在当前目标内**，属远期工作（P3，未排期）：0.3.0 依用户裁决 OQ-023 从目标列表移出（MS-01、MS-02 均不支持、不测试） | 用户："目标部署环境可能是异构而多样的"；用户 2026-10-10 裁决 OQ-023："不支持，MS-02也不，这是相当远期的工作" | 不得依赖特定云 API；所有外部依赖必须有抽象层。现有安全基线不以 OpenShift 为驱动，远期纳入时需重新评估（NFR-PORT-004）。0.5.0（ADR-0023）：安全基线为——工作空间主容器（idekube-container 镜像，入口以容器内 root 运行）符合 PSS `baseline`（无特权、能力集限于 baseline 允许集合、`RuntimeDefault` seccomp、无 hostPath/hostNetwork），可用时启用 user namespace；Supervisor sidecar、快照辅助实例与平台组件符合 PSS `restricted` |
| C-004 | **Kubernetes 优先但不绑定**：K8s 是首个且默认的 RuntimeProvider，但控制面本身不得假设工作空间一定运行在 K8s 上 | 用户第 4 点 | Workspace 领域模型不得出现 Pod/Namespace 等 K8s 概念；这些只出现在 K8s Provider 内部 |
| C-005 | 控制面自身的部署形态：必须支持在 K8s 上部署（Helm），也必须支持以单二进制 + Docker Compose 方式运行（开发/小团队）；**平台状态不使用任何 CRD**，PostgreSQL 是平台状态的唯一事实来源，RuntimeProvider 管理的 K8s 对象只是派生运行时资源（0.5.0，所有者 issue #5 确认，ADR-0022） | G-009；所有者 issue #5（2026-10-16） | 控制面不得依赖 K8s API 实现自身协调；CRD 不得作为事实来源、副本、索引或缓存；Gateway 的数据面（Envoy）不改变这一点（ADR-0026，Compose 部署随附 Envoy） |
| C-006 | 网络约束：运行时集群可能位于控制面无法主动访问的网络中（NAT 后、防火墙后） | C-003 推论 | 运行时侧组件必须能"向外拨号"连接控制面（agent 模式），控制面不向运行时集群发起连接；0.6.3（ADR-0035）起向外拨号的只有 Agent，Gateway 只连接本 Shard 的 Agent。0.6.1（所有者裁决 10，ADR-0031）：本约束只涉及控制面与运行时集群之间的连接；用户（浏览器、CLI、SSH 客户端）到位于运行时集群内的 Gateway 的入站路径由部署方提供（负载均衡、带 passthrough 的 Ingress、DMZ 中的 TCP 转发、VPN 等），平台不提供绕行机制（tunnel 模式删除） |
| C-007 | 可能没有通配符 DNS / 通配符 TLS 证书（某些企业内网） | C-003 推论 | 网关必须提供非子域名的备用路由方案（路径或端口） |

### 1.3 企业合规与安全

| ID | 约束 | 来源 | 影响 |
|---|---|---|---|
| C-008 | 审计日志必须不可篡改（至少追加写、带时间戳与操作者）且可导出 | 审计员诉求 | 审计存储独立于业务表，支持多个审计 Sink（含恒开的本地审计文件，ADR-0014）；审计写入失败时操作 fail-closed（OQ-019） |
| C-009 | 所有用户凭据（密码、OAuth token、SSH 私钥）必须加密存储；平台不得以明文持久化第三方 token | 通用安全要求 | 需要密钥管理抽象（KMS/本地密钥） |
| C-010 | 工作空间之间必须网络与文件系统隔离；默认拒绝工作空间间互访 | 多租户 | K8s Provider 需 NetworkPolicy；其他 Provider 需等价机制 |
| C-011 | 数据驻留：工作空间数据（持久卷、快照）必须留在用户指定的集群/区域 | 企业合规 | 快照存储按 Cluster/Region 可配置 |
| C-016 | **工作空间不得存在匿名访问路径**：IDE、任意应用端口、SSH 与 CLI 隧道的访问都必须经过平台认证与授权；平台不提供公开（匿名）端口，也不提供可由 Team 或平台设置开启匿名访问的开关 | 用户 2026-10-10 裁决 OQ-010："workspace不允许公开端口，一定要通过auth访问" | Gateway 不得存在绕过认证的转发分支；端口可见性仅 `private`/`team`；见 ADR-0012、FR-NET-004、INV-WS-013 |

### 1.4 技术栈（假设性约束，待确认）

| ID | 约束 | 状态 |
|---|---|---|
| C-012 | 控制面主要语言为 Go，版本固定为 **Go 1.27**（与 K8s 生态一致，单二进制分发）；模块路径 `github.com/idekube-project/idekube-platform` | **Confirmed（2026-10-10，用户裁决 Go 版本固定为 1.27）**；原假设 A-003 并入 |
| C-013 | 关系数据库为 PostgreSQL ≥ 14 | [Assumption] 见 A-004 |
| C-014 | 快照与归档的对象存储为 S3 兼容 API | [Assumption] 见 A-005 |

### 1.5 规模（已确认）

| ID | 约束 | 来源 | 影响 |
|---|---|---|---|
| C-015 | 目标规模上限：≤ 5,000 并发 `RUNNING` 工作空间、≤ 20 Cluster、≤ 10,000 用户、≤ 1,000 Team（含子 Team）、≤ 50,000 总工作空间 | 用户 2026-10-10 裁决 OQ-006："不超过"（原假设 A-002 升级为约束） | 架构不为超出本约束的全局规模做前置设计（不引入控制面/数据库分片、外部总线）；Cluster 内的 Shard（网络与运行时分区，ADR-0011/0018）是部署、故障域与单 Agent 处理规模的划分手段，不提高本约束的任何上限（0.3.4 澄清措辞，待用户确认，OQ-050）；ADR-0004 的 Revisit Trigger 保留为安全阀；NFR-SCA-002 来源改为用户 |

## 2. 假设（Assumptions）

所有假设均为**显式、可逆**，文中以 `[Assumption]` 标注的内容都应能追溯到本表或 README 的 OQ 表；若用户否定，需做影响分析。

| ID | 假设 | 理由 | 若错误的影响 | 可逆性 | 验证方法 | 关联 OQ |
|---|---|---|---|---|---|---|
| A-001 | **Confirmed（2026-10-10）→ 已并入约束 C-001**：许可证为 Apache-2.0。本行保留作历史，不再作为假设引用 | 用户裁决 OQ-005 | — | — | 已由用户确认 | OQ-005（decided） |
| A-002 | **Confirmed（2026-10-10）→ 已升级为约束 C-015**：单平台 ≤ 5,000 并发工作空间 / ≤ 20 Cluster。本行保留作历史，不再作为假设引用 | 用户裁决 OQ-006 | — | — | 已由用户确认；MS-03 规模测试验证实现达标（AC-NFR-SCA-002） | OQ-006（decided） |
| A-003 | **Confirmed（2026-10-10）→ 已并入约束 C-012**：控制面以 Go 1.27 实现。本行保留作历史，不再作为假设引用 | 用户裁决 | — | — | 已由用户确认 | — |
| A-004 | **Confirmed（0.5.0，所有者 issue #5）**：PostgreSQL 为平台状态的唯一事实来源，不使用 CRD（并入 C-005）。企业可提供 PostgreSQL ≥ 14 及其 PITR/复制能力仍为假设 | 事务、成熟、企业普遍可提供 | 需引入存储抽象层 | 中 | 用户确认企业可提供 PostgreSQL ≥ 14 与 WAL 归档；`admin preflight` 检查（ADR-0022 决策 2） | OQ-053（decided，CRD 部分）, OQ-066 |
| A-005 | 快照/归档落到 S3 兼容对象存储（MinIO 可满足内网） | 最通用 | 需要新增 SnapshotStore 实现 | 高（已抽象） | 用户确认目标环境是否有 S3 兼容存储 | — |
| A-006 | 默认 IDE 为 VS Code Web（idekube-container 的 code-server 服务）；JetBrains 为 P1，经 JetBrains Gateway 远程开发 + SSH over WebSocket 适配，不提供 JetBrains 镜像（0.5.0，ADR-0023 决策 6） | 社区事实标准；idekube-container 无 JetBrains 镜像 | 需要额外的 IDE 后端预置（气隙） | 高 | 用户确认；AC-WS-015 (3) | OQ-004 |
| A-007 | ~~Supervisor 以静态二进制注入容器，不要求镜像预装~~ **已被取代（0.5.0）**：工作空间镜像只适配 idekube-container（所有者 issue #1），镜像入口不被替换（ADR-0023）；Supervisor 以原生 sidecar 运行（ADR-0024）。本行保留作历史，不再作为假设引用；平台依赖的镜像行为见 A-015 | — | — | — | — | — |
| A-008 | **Confirmed（2026-10-10，OQ-011）**：Team 成员身份由平台手动管理（`MANUAL`）与 IdP **单向**同步（`IDP_MAPPING`，登录时 + 周期目录同步）并存；IdP 同步为 P1；不提供 SCIM（NG-012）。同步细节中的未决项见 OQ-029、OQ-030 | 用户裁决 OQ-011 | — | — | 已由用户确认；AC-IAM-009/014 验证实现 | OQ-011（decided）, OQ-029, OQ-030 |
| A-009 | 每个 Workspace 只属于一个 Team；个人工作空间通过"个人 Team"实现 | 统一模型 | 需在模型中增加 owner 类型 | 中 | 用户确认；principal-architect 评审 | OQ-003 |
| A-010 | 冷启动 P95 < 180 s；热启动 P95 < 30 s | 对标同类产品公开数据 | 仅影响验收阈值 | 高 | MS-01/02 性能测试后与用户确认阈值（AC-NFR-PERF-001/002） | — |
| A-011 | 平台不负责 DNS 记录自动创建；管理员为**每个 Shard** 预先配置通配符域名或固定主机名（ADR-0011） | 减少对云 DNS API 的依赖 | 可做成 DNS 插件 | 高 | 用户确认部署环境 DNS 能力 | OQ-028 |
| A-012 | 文中其他以 `[Assumption]` 标注的默认值（超时、保留期、阈值、同步周期、GC 宽限期、每 Cluster Shard 上限、自定义角色数量上限等） | 来自同类产品惯例 | 仅影响默认配置值 | 高 | 全部为可配置项；MS-01 dogfood 后校准；测试不得钉死默认值 | 用户已确认的默认值不再属于本假设：软删保留 7 天（OQ-009）、自动停止 2 h（OQ-012） |
| A-013 | 按 namespace 切分 Shard 后，单个 Agent 只 list/watch 本 namespace 的对象，其事件处理延迟与重连/切换时的 relist 规模可控制在 NFR-SCA-006 口径内；namespace 切分不减少 etcd 中的对象总量 | 用户 2026-10-10 裁决 OQ-042（API Server 负载、对象过多拖慢事件处理）；K8s list/watch 支持按 namespace 与标签过滤 | `maxInstancesPerShard` 与 NFR-SCA-006 数值需下调，或需要额外的事件处理优化 | 高（参数可调） | MS-03 压测：单 Shard 对象数 × 事件延迟 × relist 时长曲线（AC-NFR-SCA-006） | OQ-042（decided）, OQ-045 |
| A-014 | （0.3.6）可靠性设计中引用的 Kubernetes 公开语义成立：不可达节点上的 Pod 在节点恢复、节点对象删除或被打上 out-of-service 污点前保持 Terminating；带优雅期的删除不会让仍在运行的容器失去卷保护；client-go leaderelection 的 `leaseTransitions` 在 holderIdentity 变化时递增；非系统 ServiceAccount 的请求默认落入 APF 的 `service-accounts` FlowSchema | 评审 REL-005/022/023/025 的推演依据 | 节点分区下的卷保护、本地任期与 APF 隔离需另行设计 | 中 | 在 C-003 目标矩阵（kind、k3s、至少一个托管 K8s）上以 CT 核实（AC-RT-023、AC-RT-024、AC-RT-022）；APF 部分随 OQ-055 复核 | OQ-055 |
| A-015 | （0.5.0）idekube-container 在同一主版本的后续发布中保持镜像契约 `idekube-container/v1`（ADR-0023 决策 2 的 C1~C11：入口、运行用户、home、启动钩子、nginx `:80` 与 `/health`、容器访问令牌请求头（0.6.3 更名）、sshd + websocat `:2222`、服务表），且主容器中有 POSIX `sh`、`runuser`（或 `su`）与 `git`；0.6.0 补充：`IDEKUBE_INIT_HOME` 以 `rsync` 从 `/etc/skel` 复制、不删除 home 中已有的其他文件；`sshd_config` 包含 `sshd_config.d/*.conf`；镜像当前**不提供**"服务只监听 loopback"的开关（契约扩展 C12，OQ-080） | 契约项均已在该仓库源码中核实（ADR-0023 背景） | 平台钩子或上游认证失效，工作空间无法启动或无法访问；需要新的契约版本 | 中 | 每次发布模板版本前对该镜像运行契约一致性测试（AC-RT-030）；0.6.0 新增项见 AC-RT-030 (16)(17) | OQ-070 |
| A-016 | （0.5.0）目标 Kubernetes 版本提供原生 sidecar（`initContainers[].restartPolicy: Always`；1.29 起默认开启），Kubernetes Provider 的最低版本因此为 1.29；user namespace（`hostUsers: false`）在支持的集群上可用 | ADR-0024 依赖 sidecar 先于主容器启动、晚于主容器终止 | 需要退化为普通容器并以标记文件协调启动顺序 | 中 | C-003 测试矩阵（kind、k3s、至少一个托管 K8s）上运行 AC-RT-031 | OQ-071 |
| A-017 | （0.5.0）部署方为 kube-apiserver 启用 Secret 的静态加密（EncryptionConfiguration 或托管 K8s 的等价能力） | 工作空间机密以实例作用域的 Secret 投递（ADR-0024 决策 5），在 etcd 中以 Secret 存在 | etcd 备份中可读出工作空间机密 | 高（部署配置） | 集群内通常无法确认，安装自检输出 Unknown；部署方须在配置中声明 `security.etcdEncryptionAttested: true`，未声明时持续告警（0.6.0，REL-086 (a)）；安装文档列为前置条件 | — |
| A-018 | （0.6.0）平台数据库角色可执行 `pg_control_system()` 与 `pg_control_checkpoint()`（读取系统标识与时间线），并可读取 `pg_database.oid` | 数据库世代的身份检测（ADR-0030 决策 1） | 只能依靠续传位置超前与 epoch 回退两类迹象检测回退；原地恢复与部分 PITR 需要运维显式声明 | 高（授予 `pg_monitor` 或对两个函数的 EXECUTE） | `admin preflight` 以 `has_function_privilege` 检查并报告；托管 PostgreSQL（RDS、Cloud SQL 等）上逐一核实 | — |
| A-019 | （0.6.0）Envoy 的上游 TLS 可以按请求以插件写入的头设置 SNI 并校验对端证书的 SAN（`UpstreamHttpProtocolOptions` 的 `auto_sni`、`auto_san_validation` 与 `override_auto_sni_header`） | Gateway 确认上游就是该实例的 Supervisor（ADR-0029 决策 4） | 需要为每个实例生成上游集群（xDS 与工作空间数量相关），或由插件中继全部流量 | 中 | AC-NET-019 在固定的 Envoy 版本上验证；Envoy 升级时回归 | — |

## 3. 约束对架构的直接推论

| 约束 | 推论 |
|---|---|
| C-004 + C-006 | 运行时侧以 **Runtime Agent** 形式部署在每个 Cluster 的每个 Shard（0.3.4，ADR-0018），主动连接控制面（出站 gRPC 流），控制面不直接调用集群 API；Shard 的 Provider 作用域（K8s namespace）对控制面是不透明字符串。**部署形态（0.6.1，ADR-0031）**：每个 Shard 的 Gateway 部署在该 Shard 所在的集群（同一网络）中，直连工作空间实例的 Supervisor 入口；0.6.3 起 Gateway 不再连接控制面，而是经本 Shard Agent 的中继（ADR-0035）；用户到 Gateway 443 入口的路径由部署方提供，须满足 ADR-0031 决策 3 的要求 |
| C-005 | 控制面真相源为关系数据库，不使用任何 CRD；K8s 对象是 RuntimeProvider 管理的派生运行时资源，删除只依据 DB 中的删除依据（ADR-0022、ADR-0027） |
| C-007 | 网关路由策略为插件化：子域名（默认）与路径前缀（备用），按 Shard 配置（ADR-0011）；与 Gateway 的部署位置无关（ADR-0031） |
| C-008 | 审计子系统独立于业务数据库表，采用分层持久化：本地审计文件 + 同事务 outbox/追加表 + 外部 Sink（ADR-0014） |
| C-010 | RuntimeProvider 接口必须包含"隔离策略"参数，而非由 Provider 自行决定 |
| C-016 | Gateway 认证管线无旁路分支；不存在匿名可见性（ADR-0012） |

## 4. 开放问题

- OQ-005：**已裁决（decided, 2026-10-10）**——Apache-2.0，并入 C-001。
- OQ-006：**已裁决（decided, 2026-10-10）**——不超过 5,000 并发 / 20 Cluster，见 C-015。
- OQ-007：**已裁决（decided, 2026-10-10）**——不要求 FIPS / 国密，见 NG-011。
