# ADR-0024：Supervisor 改为侧重带外数据操作的 sidecar；Agent 主动连接与实例身份证明；工作空间机密按类型投递

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed（0.5.0 新增）。"Supervisor 为 sidecar、侧重带外数据操作（文件管理、仓库克隆、数据备份）"与"工作空间机密允许按需经 Pod spec、Kubernetes Secret 与文件提供"为所有者已确认的决定（issue #2）。**取代 [ADR-0016](ADR-0016-instance-identity-bootstrap.md) 全文**（实例身份引导）；取代 NFR-SEC-010 第 (1) 条"工作空间机密不得写入任何 K8s Secret、Pod spec 或文件"；取代 [ADR-0019](ADR-0019-binaries-and-naming.md) 中 `idekube-supervisor run`"由 Provider 注入工作空间实例"与"容器内路径 `/.idekube/bin/idekube-supervisor`"两处表述；取代 [ADR-0018](ADR-0018-shard-unified-partition.md) §11 中集群级 `tokenreviews: create` 的需要（OQ-044）。**0.6.0**：决策 3 与决策 1/5 中实例身份证明相关的行、决策 5 的"工作空间 token"行 superseded by [ADR-0028](ADR-0028-shard-workload-identity-mtls.md)；驱动因素 1 后半句、决策 2"IDE 流量与上游认证"行、决策 6"sidecar 运行中崩溃"行、决策 8 的入口方式 superseded by [ADR-0029](ADR-0029-supervisor-workspace-ingress-proxy.md)；另有补充 0.6.0（快照执行者的读取能力、符号链接规则、钩子版本化、Secret 创建顺序、git 凭据助手、etcd 静态加密声明），见文末。**0.6.3：决策 5 中 `access-token`（上游访问令牌）由控制面生成并经 `workspace_secrets` 传入、sidecar 以它确认来自 Gateway 的请求 superseded by [ADR-0035](ADR-0035-gateway-via-shard-agent.md) 决策 3**（改由 Agent 在创建 `idk-ws-*` 时生成，只用于 Supervisor → nginx；Gateway 来源改为 mTLS） |
| 日期 | 2026-10-20 |
| 关联需求 | FR-RT-006, FR-RT-011, FR-IAM-012, FR-WS-002, FR-WS-003, FR-WS-008, FR-WS-017, FR-WS-020, FR-STO-002, FR-SCM-002, NFR-SEC-010, NFR-SEC-011, NFR-OPS-005, INV-RT-007, INV-RT-008, INV-IAM-006, AC-RT-013, AC-RT-031, AC-RT-032, AC-NFR-SEC-010, FS-005, FS-031, FS-062 |
| 相关 | [ADR-0023](ADR-0023-idekube-container-image-contract.md)（镜像契约与交接）；[ADR-0026](ADR-0026-gateway-envoy-and-authn-plugin.md)（Gateway 直达主容器，活动由 Gateway 上报）；[ADR-0027](ADR-0027-resource-gc-deletion-evidence.md)（实例附属对象的回收） |
| 上游 | 所有者 issue #2（2026-10-16）："Supervisor 调整为 sidecar，支持带外文件管理、仓库克隆、数据备份等功能，并减少与其他管理组件的耦合。工作空间机密允许按需通过 Pod spec、Kubernetes Secret 和文件提供"；用户 2026-10-10 对原设计的评价"Supervisor 这个设计比较可疑"（OQ-044/055） |

## 背景

0.4.0 的 Supervisor 是工作空间容器的 PID 1：它克隆仓库、启动 IDE、反代 IDE 流量并校验 Gateway 带来的实例 token、提供内置 SSH 服务、上报心跳与端口、执行 RUNNING 快照，并以投射 ServiceAccount token 向 Agent `Register`，由 Agent 以 TokenReview 校验后在内存中下发全部机密（ADR-0016）。这带来了：

- 与镜像强耦合（替换入口，ADR-0023 背景）；IDE 流量经 Supervisor，使 Supervisor 的故障等于 IDE 不可用；
- Agent 需要集群级 `tokenreviews: create`（OQ-044），切换后的集中重新注册对 kube-apiserver 形成洪泛（OQ-055 第 3 项），Supervisor 需要定位活跃 Agent（OQ-055 第 2 项）与跟随 Agent CA 轮换（OQ-055 第 4 项）；
- "机密只在内存"的规则使镜像自带的服务（nginx 的 `IDEKUBE_ACCESS_TOKEN`、sshd 的 `authorized_keys`、终端里的 git）无法使用平台机密。

## 决策驱动因素

1. 主容器的启动流程与数据路径不依赖 Supervisor（ADR-0023）；Supervisor 故障不使 IDE 不可用。
2. 去掉不必要的长期控制流与注册流程；Agent 不需要任何集群级权限。
3. 每类工作空间机密有明确的投递方式、访问范围、轮换、清理与备份处理；不进入持久卷与快照。
4. 身份依据仍是"只有该实例这一次运行拿得到的凭据"，不以网络位置为依据（ADR-0016 驱动 2 保持）。

## 备选方案

### 身份与控制流方向

| 方案 | 评估 |
|---|---|
| A 保留 ADR-0016：Supervisor 出示投射 token 主动 `Register`，Agent 以 TokenReview 校验 | 需要集群级权限；切换后 Register 洪泛；Supervisor 定位活跃 Agent 与 CA 轮换问题仍在 |
| B Supervisor 不需要任何身份：Agent 经 K8s exec 在容器内执行操作 | 每次操作都经 kube-apiserver，与 OQ-042（API Server 负载）冲突；exec 权限过大 |
| **C（选定）实例身份证明 + Agent 主动连接**：Agent 在创建实例时生成该实例专属的凭据（Supervisor 的 TLS 服务端证书与私钥、Agent 访问令牌），写入只挂载到该 Pod sidecar 的 Secret；Agent 按 Pod IP 连接 Supervisor，以证书固定确认对端、以访问令牌向 Supervisor 证明自己 | 无集群级权限；无注册流程与注册洪泛；Agent 切换后由新 leader 依 Secret 重连（读取已在 informer 缓存中）；对端身份以密钥持有证明，不以 IP 为依据 |

### 工作空间机密

| 方案 | 评估 |
|---|---|
| D 维持"只在内存"（NFR-SEC-010 (1)） | 镜像自带服务无法使用；被所有者放宽 |
| E 一律放入 Pod spec 环境变量 | 机密明文进入 Pod 对象与 etcd，并被 `kubectl get pod -o yaml` 读出 |
| **F（选定）按类型选择最窄的方式**：以实例作用域的 Secret 为载体，按需以文件（tmpfs）或 `secretKeyRef` 环境变量提供给指定容器；Pod spec 只出现引用与非机密值 | 机密不进入 Pod 对象与持久卷；载体随 Pod 回收；访问范围可按容器限定 |

## 决策

### 1. Pod 结构（Kubernetes Provider）

| 容器 | 镜像 | 运行方式 | 安全上下文 |
|---|---|---|---|
| `supervisor`（`initContainers` 中，`restartPolicy: Always`，即 K8s 原生 sidecar） | `idekube-supervisor`（版本跟随 Agent，ADR-0018 补充 0.3.6 §3） | `idekube-supervisor run`；先于主容器启动，`startupProbe` 通过后主容器才启动；主容器退出后才被终止 | PSS `restricted`：`runAsNonRoot`、`runAsUser` = 模板 `userUID`、`readOnlyRootFilesystem`、`capabilities: drop [ALL]`、`allowPrivilegeEscalation: false` |
| `workspace`（主容器） | 模板版本解析出的 idekube-container 镜像（按 digest） | 镜像自身入口（ADR-0023 C1） | ADR-0023 决策 3 的 `baseline` 档位 |

卷：

| 卷 | 来源 | 主容器挂载 | sidecar 挂载 |
|---|---|---|---|
| 持久卷 | PVC `idk-vol-<volumeId>` | `/home/idekube`（`persistentDir`） | 同路径（克隆、快照、文件操作） |
| `idk-run` | `emptyDir{medium: Memory}` | `/run/idekube` | `/run/idekube` |
| 平台钩子 | ConfigMap `idk-workspace-hook`（每个 Shard namespace 一个，内容随 Agent 版本固定） | 子路径挂载为 `/etc/idekube/startup.bash/90-idekube-platform.sh`（0755） | — |
| 工作空间机密 | Secret `idk-ws-<instanceId>` | `/run/idekube/secrets`（tmpfs，0400，属主为 `userUID`） | 只投射 `git-credentials` 与 `access-token` 两项到 `/run/idekube/supervisor/` |
| 实例身份证明 | Secret `idk-sup-<instanceId>` | 不挂载 | `/run/idekube/supervisor/credential` |
| `/dev/shm` | `emptyDir{medium: Memory, sizeLimit}`（模板要求时，ADR-0023 决策 3） | `/dev/shm` | — |

`automountServiceAccountToken: false`；不再创建 `idk-workspace` ServiceAccount，不再挂载投射 token 卷。Pod 的 `restartPolicy: Never` 只约束主容器；sidecar 由 kubelet 按 `restartPolicy: Always` 独立重启，不影响主容器。

### 2. 职责重新分配

| 职责 | 0.4.0 | 0.5.0 |
|---|---|---|
| IDE 与服务的启动、托管 | Supervisor（PID 1） | 主容器（镜像的 supervisord，ADR-0023） |
| SSH 服务 | Supervisor 内置 SSH `:22998` | 主容器 sshd + websocat（ADR-0023 C9） |
| IDE 流量与上游认证 | 经 Supervisor `:22999`，校验实例 token | Gateway 直达主容器 `:80`，nginx 以上游访问令牌认证（决策 5） |
| 活动检测 | Supervisor 心跳（IDE WebSocket、SSH、隧道、终端输出） | Gateway 按工作空间汇总连接与请求活动并上报（ADR-0026）；Supervisor 不再上报心跳 |
| 存活 / 僵尸检测 | Supervisor 心跳缺失 | 主容器 `main` 服务健康（Supervisor 观察 `/health`）+ Pod 状态（Provider 观察）；见决策 6 |
| 端口发现 | Supervisor 扫描 `/proc/net/tcp` | 不变（sidecar 与主容器共享网络命名空间），排除平台入口端口（INV-WS-016） |
| 状态上报 | Supervisor → Agent 长期流 | Agent → Supervisor 的 `WatchStatus` 流（决策 3） |
| 仓库克隆（内容初始化） | Supervisor | Supervisor（带外，决策 4） |
| 初始化任务与每次启动的任务 | Supervisor 启动的子进程 | 平台钩子启动的任务执行器在主容器中以 `idekube` 运行（决策 4） |
| RUNNING 快照 / 数据备份 | Supervisor | Supervisor（带外，决策 7） |
| 带外文件管理 | — | Supervisor（P1，决策 8） |
| IDE 内通知 | Supervisor 投递给 IDE | Supervisor 投递到主容器的终端会话（`wall`，best-effort）；控制台与落地页通知为契约扩展提案（ADR-0023 后果） |
| 启动日志（FR-WS-020） | Supervisor 流式上报 | 主容器 stdout（supervisord）经 Agent 读取容器日志（`pods/log`）+ Supervisor 上报的任务日志 |

### 3. 管理接口与身份（实例身份证明的新适用范围）

- **实例身份证明**：Agent 在 `CreateInstance` 时为该实例生成 (a) Supervisor 的 TLS 私钥与自签证书、(b) Agent 访问令牌（256 位随机值），写入 Secret `idk-sup-<instanceId>`（`ownerReferences` 指向该 Pod），只挂载到该 Pod 的 sidecar。快照辅助实例同理（`idk-sup-snap-<snapshotId>`）。这组凭据就是本平台的**实例身份证明**（术语已确认，issue #7；适用范围见 README §7）：它由 Provider 为实例的这一次运行生成、只交付给该实例的 Supervisor（或快照辅助实例），用于 Agent 与 Supervisor 之间的相互确认；它不是工作空间机密，不交付给主容器，不能访问任何平台或集群 API。
- **连接方向**：Agent 主动连接 Supervisor（Pod IP + `22999`，经 Provider 的实例地址）。Agent 以证书固定确认对端（只接受该实例的证书，不使用 CA，因此不存在 CA 轮换问题）；Supervisor 只接受携带该实例 Agent 访问令牌的请求（常数时间比较）。不以 Pod IP 作为身份依据：IP 被复用时对端拿不出该实例的私钥。
- **接口**（`idekube.runtime.supervisor.v1`，Supervisor 实现、Agent 调用，runtime interfaces §3）：`WatchStatus`（长期服务端流：内容就绪、主服务健康、端口、任务状态）、`InitContent`（来源与目标目录）、`GetRepoConfig`（读取 `.idekube.yaml` 原文）、`ApplyTasks`（投递任务脚本）、`UpdateAuthorizedKeys`、`Snapshot`/`Restore`（带预签名分片 URL）、`Notify`、`FileOps`（P1）、`Shutdown`。没有 `Register`，没有 Supervisor 发起的心跳与长期上行流。
- **Agent 切换**：新 leader 从 informer 缓存读取本 Shard 的 `idk-sup-*` Secret 与 Pod，逐个重连 `WatchStatus`（有并发上限与抖动退避）；kube-apiserver 的负载只有一次 list/watch（不再有 TokenReview）。
- **Agent 的权限**（取代 ADR-0018 §11 与 OQ-044 的默认值）：Shard namespace 内的 Role：pods（create/get/list/watch/delete）、`pods/log`（get）、persistentvolumeclaims、secrets（create/get/list/watch/delete，限 `idk-pull-*`、`idk-sup-*`、`idk-ws-*` 与自身凭据 `idk-agent-credential` 的条件更新）、configmaps（create/get/update，限 `idk-workspace-hook`）、networkpolicies、jobs、events（read）、`coordination.k8s.io/leases`。**集群级权限：无**；容量来源的只读 nodes 仍为可选（ADR-0018 §9）。

### 4. 内容初始化、任务与平台钩子

- **平台钩子**（ConfigMap `idk-workspace-hook`，在镜像契约 C4 的时点以 root 运行，必须在数秒内返回，不阻塞 supervisord）：(1) 若存在 git，写入系统级 `credential.helper=store --file=/run/idekube/secrets/git-credentials`（写在容器文件系统 `/etc/gitconfig`，不写入 home）；(2) 写 `/etc/profile.d/99-idekube.sh`，使登录 shell 从 `/run/idekube/secrets/env` 与 `/run/idekube/env` 读取环境变量；(3) 以 `userUID` 写标记 `/run/idekube/state/home-ready`；(4) 以 `idekube` 用户在后台启动任务执行器 `/run/idekube/bin/task-runner`（脚本由 Supervisor 在 sidecar 启动时写入 `idk-run`）。钩子依赖主容器中的 POSIX `sh`、`runuser`（或 `su`）与 `git` [Assumption A-015 的一部分：验证方式为 AC-RT-030 (5)]。
- **克隆（仓库来源，`contentInitializedAt` 为空时）**：Supervisor 等待 `home-ready` 标记（保证镜像先完成 `/etc/skel` 初始化，否则 home 非空会跳过初始化）→ 以 `userUID` 在 `<persistentDir>/.idekube/tmp/clone-<instanceId>` 克隆并检出 ref（git 凭据来自 `/run/idekube/supervisor/git-credentials`）→ 原子改名为 `workingDir`（目标已存在且不是上一次平台创建的失败残留时，不覆盖，报告 `ContentInitConflict`）→ 写 `<persistentDir>/.idekube/state/content-initialized`（来源、ref、时间）→ `WatchStatus` 报告 `contentReady`，控制面写 `contentInitializedAt`。克隆失败只清理该临时目录（REL-073）。**完成条件**：克隆与检出成功且标记已写入。快照来源的内容由 `RestoreVolume` 在实例启动前完成（不变）。
- **任务**：Supervisor 读取 `.idekube.yaml` 回传控制面，控制面合并模板与 Project 的任务（ADR-0025）后经 Agent `ApplyTasks` 下发；Supervisor 把每个任务写为 `/run/idekube/tasks/<nn>-<name>.{init,command}.sh`；任务执行器依次执行 `init`（每个工作空间只成功执行一次，完成标记在 `<persistentDir>/.idekube/state/tasks/`）后在后台运行 `command`，状态写 `.status`、日志写 `/run/idekube/logs/`，Supervisor 读取并上报。已知限制：任务执行器的进程不在 supervisord 之下，停止时与主容器一起在优雅期结束时被终止 [Assumption：验证方式为 AC-RT-031 (4)]。

### 5. 工作空间机密按类型的投递规则（取代 NFR-SEC-010 第 (1) 条）

| 类型 | 载体与投递方式 | 访问范围 | 轮换 | 清理 | 备份处理 |
|---|---|---|---|---|---|
| 用户 secret 环境变量（`secret: true`） | DB 信封加密；启动时由 Agent 写入 Secret `idk-ws-<instanceId>` 的 `env` 键；主容器以文件 `/run/idekube/secrets/env`（tmpfs）读取（经 `/etc/profile.d` 进入登录 shell）；需要进程环境的变量以 `secretKeyRef` 注入主容器 | 只主容器；sidecar 不可见 | 启动时取值，修改在下次启动生效（FR-WS-024） | Secret 随 Pod 回收（`ownerReferences`）；实例终态时 Agent 立即删除 | 不在持久卷中，不进入快照；etcd 中以 Secret 存在，部署方须为 etcd 启用静态加密 [Assumption A-017] |
| git / SCM 凭据（短期 token） | Secret `idk-ws-<instanceId>` 的 `git-credentials` 键（git `store` 格式）；主容器经系统级 credential helper 读取，sidecar 克隆时读取 | 主容器与 sidecar | Agent 在 token 到期前（剩余 ≤ 50%）更新 Secret，kubelet 更新挂载文件 [Assumption：传播延迟约 1 min，token TTL ≥ 1 h，验证方式为 AC-RT-032 (2)] | 同上 | 同上；`/etc/gitconfig` 位于容器文件系统，不在持久卷中 |
| 上游访问令牌（Gateway → 主容器 nginx） | 控制面在启动时生成（DB 信封加密），经 `CreateInstance` 交给 Agent 写入 `idk-ws-<instanceId>` 的 `access-token` 键，主容器以 `secretKeyRef` 注入 `IDEKUBE_ACCESS_TOKEN`；Gateway 经路由表获得（只在内存） | 主容器（nginx）、本 Shard 的 Gateway，以及 sidecar（只用于校验带外文件管理入口的来源，P1：`access-token` 键同样投射给 sidecar） | 每次启动生成新值 | 同上；Gateway 在路由删除时丢弃 | 同上 |
| 实例身份证明（Agent ↔ Supervisor） | Secret `idk-sup-<instanceId>`，只挂载到 sidecar | 只 sidecar 与本 Shard 的 Agent | 每次启动生成新值 | 同上 | 同上 |
| 工作空间 token（工作空间内 CLI） | Secret `idk-ws-<instanceId>` 的 `workspace-token` 键，文件 `/run/idekube/secrets/workspace-token` | 只主容器 | 每次启动 | 同上 | 同上 |
| SSH 授权公钥（公开信息） | 主容器环境变量 `IDEKUBE_AUTHORIZED_KEYS`（Pod spec，非机密）；运行中由 Supervisor 经 `UpdateAuthorizedKeys` 改写 `~/.ssh/authorized_keys` | — | 用户增删公钥时更新 | 每次启动被环境变量覆盖为当前值 | `authorized_keys` 在持久卷中（公开信息） |
| 镜像拉取凭据 | `kubernetes.io/dockerconfigjson` Secret `idk-pull-<instanceId>`（不变） | kubelet | 每次启动 | 同上 | — |
| 对象存储预签名 URL | 只在 Agent 与 Supervisor（或快照辅助实例）之间的 TLS 流中，内存持有（不变） | sidecar | 每个分片短期有效 | — | — |

共同规则：机密只出现在实例作用域的 Secret 中（Pod spec 中只有 `secretKeyRef`/卷引用与非机密值），不出现在 ConfigMap、镜像、日志、审计与持久卷中；平台在 Shard namespace 中创建的 Secret 只有 `idk-pull-*`、`idk-ws-*`、`idk-sup-*`（均随实例回收）与 Agent 自身凭据；DB 的响应缓存不保存一次性明文（不变）。工作空间用户在容器内拥有 root，能读取主容器中的全部机密——这些机密本来就属于该用户的工作空间（与 ADR-0016 决策 4 接受的残余风险同类）。

### 6. sidecar 的启停与故障对主容器的影响

| 情况 | 行为 |
|---|---|
| sidecar 启动失败（`startupProbe` 不通过） | 主容器不启动；超过 `PROVISIONING` 截止时间 → `FAILED(ProvisioningTimeout)` |
| sidecar 运行中崩溃 | kubelet 重启 sidecar，主容器与 IDE 不受影响；期间端口与状态不更新、快照与文件操作返回 `UNAVAILABLE` 并由控制面重试；克隆中断后从临时目录重新开始；工作空间加 condition `SupervisorUnavailable`（信息级） |
| Agent 无法连接 sidecar（网络或凭据错误） | 同上 condition；不停止工作空间；审计 `runtime.supervisor.connect_denied` |
| 主容器退出或崩溃 | 实例 `STOPPED`/`FAILED`（不变）；kubelet 随后终止 sidecar |
| 主服务长时间不健康（`/health` 的 `main` 为 false） | 超过 `workspace.heartbeat.unhealthyAfter` → condition `Unreachable`，暂停不活动计时；超过 `unreachableForceStopAfter` → 按策略强制停止（FS-005） |
| 停止 | 主容器先收到 SIGTERM；sidecar 在主容器退出后收到 SIGTERM，执行 `sync` 后退出 |

### 7. 备份一致性

- 归档与 STOPPED 快照由快照辅助实例（`idekube-supervisor snapshot`）在卷未挂载时执行，文件系统一致。
- RUNNING 快照由 sidecar 执行：`sync` 后打包持久目录（排除 `excludePaths`），只保证文件系统级的崩溃一致，不保证应用一致（FR-WS-005，不变）；打包期间写入的文件可能处于中间状态，快照元数据标注 `consistency: CRASH_CONSISTENT`。
- 快照与备份从不包含 `/run/idekube`（tmpfs）中的任何内容。

### 8. 带外文件管理（P1）

Supervisor 在 `22998` 提供 HTTP 文件端点（列出、下载、上传、删除，范围限于 `persistentDir`，以 `userUID` 执行），由 Gateway 经平台入口 `/_idk/files/` 转发（要求 `scope = full` 与 `workspace.access`，访问审计照常；ADR-0026）。它与主容器无关，主容器停止时不可用（停止的工作空间的文件操作经快照辅助实例为后续提案）。

## 后果

- 正面：主容器不依赖 Supervisor；Agent 不需要集群级权限（OQ-044 的默认值改为"零集群级权限"）；注册洪泛、TokenReview 缓存与 APF、Supervisor 定位活跃 Agent、Agent CA 轮换四项复核输入（OQ-055 第 2~4 项）不再存在；快照数据面协议（OQ-055 第 1 项）随 `Snapshot`/`Restore` 方法定义。
- 负面：工作空间机密进入 etcd（以 Secret 形式，需部署方开启静态加密，A-017）；Agent 需要读取 Secret 与容器日志；依赖 K8s 原生 sidecar（A-016）；任务执行器依赖主容器中的 shell 工具；Supervisor 镜像需要包含 git 客户端（实现方式与依赖须按 AGENTS.md 另行批准）。
- 需同步的工件：NFR-SEC-010/011、FR-RT-006/011、FR-IAM-012、FR-WS-003/008/017/020、INV-RT-007/008、INV-IAM-006、runtime spec §5.1~§5.3/§9/§12 与 interfaces §1/§3、storage spec §5.1、data-flow §2/§6、AC-RT-002/013、AC-RT-031/032（新增）、AC-NFR-SEC-010/011、FS-005/031/038 改写、FS-062（新增）、T-RT-04/05/06/09、README OQ-032/044/055、术语"实例身份证明""Supervisor"。

## 补充（0.6.0）：被取代的部分与新增规则

### 1. 被取代的部分

| 本 ADR 的位置 | 取代者 | 新规则摘要 |
|---|---|---|
| 驱动因素 1 后半句"Supervisor 故障不使 IDE 不可用"；决策 2"IDE 流量与上游认证"行；决策 6"sidecar 运行中崩溃"行；决策 8 的入口方式 | ADR-0029 | Supervisor 在 `:22998` 提供工作空间入口，Gateway 只连接它；sidecar 故障期间该工作空间的入口不可用 |
| 决策 3 全部（实例身份证明的生成与存储、Agent 访问令牌、证书固定、切换后读取 `idk-sup-*`、Agent 的 Secret list/watch）；决策 1 卷表"实例身份证明"行；决策 5 表"实例身份证明"行与"工作空间 token"行 | ADR-0028 | Shard CA + 投射 ServiceAccount token 离线证明 + 短期证书 + mTLS；工作空间 token 删除 |

决策 2 的其余行、决策 4、决策 5 的其余行与决策 7 仍有效，并受下列补充约束。

### 2. 快照执行者的读取能力与失败语义（REL-078）

- **STOPPED 快照、归档与恢复**由快照辅助实例执行，容器以 root 运行，只加 `CAP_DAC_OVERRIDE`、`CAP_CHOWN`、`CAP_FOWNER`、`CAP_FSETID`（均在 PSS `baseline` 允许的集合内，Shard namespace 本就是 `baseline`），`allowPrivilegeEscalation: false`、`readOnlyRootFilesystem`；因此能读取 home 中任何属主与权限的文件，恢复时保留属主、权限位与 setuid/setgid 位。0.5.0 runtime spec 中"PSS `restricted`、`runAsUser` = `userUID`（或 root 只读打包）"的写法作废。
- **RUNNING 快照**仍由 sidecar 以 `userUID` 执行（PSS `restricted`）：遇到不可读的文件 → 快照 `FAILED`，原因 `UNREADABLE_FILES`，详情列出前 100 个路径与总数，提示"以 `sudo chown` 修正属主，或停止工作空间后创建快照"；**不得**跳过不可读文件而标记 `READY`。
- 任何快照的元数据记录 `skippedFiles` 与 `unreadableFiles`；二者非零的快照不能 `READY`，因此不能作为归档删卷的依据（SMR-04、INV-WS-007 的前提）。

### 3. 共享卷与符号链接（REL-087、ARCH-093）

- sidecar 与主容器处于同一信任域：持久卷与 `idk-run` 的内容由主容器的 root 完全控制。sidecar 对它们的一切访问（克隆、`GetRepoConfig`、任务脚本写入、快照打包、文件端点、`authorized_keys` 与 host key 写入）都以 `openat2(RESOLVE_BENEATH | RESOLVE_NO_SYMLINKS)` 的语义解析路径并限定在目标目录树内；打包不跟随符号链接（以链接本身入包）；恢复拒绝绝对路径、`..`、设备文件与指向树外的硬链接。
- sidecar 的凭据（证书私钥、Shard CA bundle、投射 token）只在 sidecar 专属的 `emptyDir{medium: Memory}` `idk-sup-run` 与投射卷中，不在任何与主容器共享的卷中（ADR-0028）；git 凭据与上游访问令牌经只挂载到 sidecar 的投射卷提供。
- Agent 把 sidecar 视为不可信输入源：`WatchStatus` 的字段、端口号、任务日志与 `GetRepoConfig` 的结果都有大小与取值校验（`.idekube.yaml` 只接受普通文件、≤ 256 KiB）。
- 主容器进程抢先绑定 `22998`/`22999` 时 sidecar 无法启动或无法被确认（对端拿不出证书），Agent 以 condition `SupervisorUnavailable{reason: IdentityMismatch | PortConflict}` 报告；影响只限于该用户自己的工作空间。

### 4. 平台钩子的版本化（ARCH-097）

- ConfigMap 名改为 `idk-workspace-hook-<agentVersion>`；Pod 引用与其 sidecar 镜像同一版本的钩子；不再被任何 Pod 引用的旧版本由 Agent 在 Resync 时删除。

### 5. 实例 Secret 的创建顺序与清理（REL-086 (c)）

- 先创建 Pod，再创建 `idk-pull-*` 与 `idk-ws-*`，二者在创建请求中即带指向该 Pod 的 `ownerReferences`；Pod 在 Secret 出现之前停留在等待卷的状态。Agent 在两步之间崩溃时，Pod 超过 `PROVISIONING` 截止时间后被删除，不会留下没有 owner 的 Secret；K8s 的垃圾回收随 Pod 删除 Secret。实例终态时 Agent 仍立即删除这些 Secret（INV-RT-002）。

### 6. git 凭据助手（REL-086 (e)）

- 平台钩子写入的系统级 `credential.helper` 改为平台提供的只读助手（`/run/idekube/bin/git-credential-idekube`，只实现 `get`，从 `/run/idekube/secrets/git-credentials` 读取），不再使用会尝试写回的 `store` 助手。用户自行配置的其他助手（如全局 `store`）可能把短期 token 写入 home 并进入快照：短期 token 的有效期限定了影响，控制台的 SCM 授权页给出提示。

### 7. etcd 静态加密的声明（REL-086 (a)）

- 集群内通常无法确认 kube-apiserver 是否启用了 Secret 的静态加密。安装自检输出 `Unknown`，并要求部署方在配置中显式声明 `security.etcdEncryptionAttested: true`；未声明时持续告警（不阻止安装）。A-017 与 AC-NFR-SEC-010 同步改写。
- 安装文档提示：命名空间级的备份工具会把 `idk-ws-*`、`idk-shard-ca` 与 `idk-agent-credential` 一并备份，应排除或加密。
