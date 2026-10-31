# ADR-0019：二进制、子命令、镜像与组件命名

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed；0.3.6 补充：更正"接口不变"、子系统与模块名对应、指标命名、新增 `admin preflight`；0.3.7 补充：更正 `admin preflight` 的作用；**0.5.0**：`idekube-supervisor run`"由 Provider 注入工作空间实例"与容器内路径 `/.idekube/bin/idekube-supervisor` superseded by [ADR-0024](ADR-0024-supervisor-sidecar-and-workspace-secrets.md)（`run` 改为以 K8s 原生 sidecar 运行，不再拷入工作空间容器，不再要求为任意镜像静态注入）；`gateway` 子命令改为 Envoy 旁的认证插件进程（[ADR-0026](ADR-0026-gateway-envoy-and-authn-plugin.md)），镜像清单另需固定版本的上游 Envoy 镜像。**0.6.1：补充第 2 条中认证插件职责里的"隧道终结"随 tunnel 模式删除（[ADR-0031](ADR-0031-remove-tunnel-mode.md)）**；**0.7.1 补充**（所有者 2026-10-31 批准）：决策 1 表中 `idekube-agent`"单角色，无运行子命令"superseded by [ADR-0035](ADR-0035-gateway-via-shard-agent.md)（`run` 与 `issuer`）；镜像 tag 约定 `vX.Y.Z` 与 chart 版本同步；**0.7.2 补充**：控制台以 `embed` 打进 `idekube-platform`（所有者 2026-10-31 批准）；`idekube-agent preflight` 与 `idekube-agent netprobe`（0.7.3 decided，OQ-101，所有者 2026-10-31 批准；发布与安装文档的附加要求见补充 0.7.3） |
| 日期 | 2026-10-10 |
| 关联需求 | FR-ADM-001, FR-ADM-005, FR-ADM-007, FR-NET-006, FR-PLG-003, FR-RT-006, FR-STO-002, NFR-OPS-001, NFR-OPS-002, NFR-OPS-003, NFR-PORT-002, NFR-PORT-003, C-005, C-012, A-007, INV-PLG-001, AC-PLG-002, AC-RT-011, AC-ADM-001 |
| 相关 | [ADR-0016](ADR-0016-instance-identity-bootstrap.md)（实例身份证明：流程不变，快照辅助实例只改变打包方式）；[ADR-0018](ADR-0018-shard-unified-partition.md) §1（supervisor 镜像属于 Cluster 级 `provider_config`）与 §14、OQ-047（Gateway 部署形态，不在本 ADR 决定）；[ADR-0007](ADR-0007-plugin-mechanism.md)、[ADR-0015](ADR-0015-plugin-registration-and-call-wrapping.md)（插件机制不变，本 ADR 只规定官方外部插件的命名）。本 ADR 不取代任何既有 ADR |
| 上游 | 用户 2026-10-10 审阅并批准命名统一方案，裁决：(1) 快照辅助程序并入 supervisor，不再保留独立的快照辅助二进制与镜像（见背景第 4 项）；(2) 运维命令按凭据划分；(3) 以新增 ADR + 同步修订的方式落地 |

## 背景

0.3.4 基线中，二进制、子命令、镜像与组件的命名不一致：

1. 把不存在的二进制 `idekube-server`、`idekube-controller`、`idekube-gateway` 当作组件名使用（architecture §2/§3/§5、data-flow 时序图、identity/tenancy/gateway spec 的"宿主进程"），而它们实际上是 `idekube-platform` 的子命令。
2. AP-5 写"一个二进制、多个角色（`server`/`controller`/`gateway`/`agent`）"，与 architecture §3（agent 是独立二进制）、[ADR-0001](ADR-0001-runtime-provider-abstraction-and-agent-model.md) 以及 AC-PLG-002（控制面二进制不链接 `k8s.io/client-go`）矛盾。
3. `idekube-platform` 的子命令被写成用户 CLI `idekube` 的子命令：`idekube all-in-one`（AC-RT-011、system-context §4）、`idekube migrate`（FR-ADM-007）。校验平台配置文件的 `config validate`（NFR-OPS-002、AC-ADM-001、plugin-framework spec §10）和需要直连 DB 与 KEK、没有对应 API RPC 的应急操作 `admin keys rotate --revoke-all`（identity spec §9）也挂在 CLI 上。
4. 镜像清单含 `idekube-snapshot-helper`（architecture §3），Agent 配置含 `snapshot.helperImage`（runtime spec §6），但仓库结构（implementation-plan §3）的 `cmd/` 下没有对应二进制。
5. supervisor 拷进容器后改名为 `/.idekube/bin/supervisor`，与二进制名不一致；官方外部插件的示例命名不统一（`ldap-idp`、`idekube-ldap-idp`、`idekube-vault-kp`）；AC-PLG-002 写"server 二进制"，而不存在这个二进制。

这些名称会进入 Helm values、镜像仓库、日志 `component` 字段、进程装配目录与运维手册，属于对外契约；术语表（README §7）要求一个概念只有一个名字。需要一套规则，规定每一层叫什么，以及子命令按什么原则归属到哪个二进制。

## 决策驱动因素

1. **单一控制面二进制**（C-005、AP-5）：控制面的 server、controller、gateway 三个角色共用一个二进制，`all-in-one` 与单机 Compose 部署才简单。
2. **依赖隔离**（INV-PLG-001、AC-PLG-002）：Provider SDK（如 `k8s.io/client-go`）只出现在运行时侧，控制面二进制不链接。
3. **静态链接**（A-007）：supervisor 被注入任意用户镜像，必须是静态二进制（`CGO_ENABLED=0`）。
4. **按凭据划分命令**：需要 DB、KEK 或平台配置文件的命令，只能在持有这些凭据的部署环境中执行；用户 CLI 只持有 PAT 或会话，只能调用公开 API。把两类命令放进同一个二进制，要么让 CLI 读取平台配置或直连 DB，要么让人误以为这些操作经过 API 的授权与审计。
5. **代码复用与气隙成本**：快照辅助实例的打包/上传与身份出示逻辑，与 supervisor 的 RUNNING 快照路径相同（ADR-0016 决策 1 已让二者使用同一身份机制）；每多一个镜像，气隙环境就要多同步一个（NFR-PORT-002）。
6. **可机械推导**：组件名、二进制名、镜像名、chart 名、`cmd/` 与 `internal/` 目录名之间的对应关系应能按规则推出，不需要逐个记忆。

## 备选方案

| 方案 | 说明 | 评估 |
|---|---|---|
| A（否决）拆成 `idekube-server`、`idekube-controller`、`idekube-gateway` 三个二进制 | 与 0.3.4 文本中的组件名一致 | 违背 C-005 与 AP-5 的单一控制面二进制；`all-in-one` 还需要一个组合二进制；镜像与 chart 数量增加，发布与气隙同步成本上升 |
| B（否决）把 CLI 改名为 `idekubectl`，以免与 `idekube-*` 混淆 | 从名字上区分用户工具与服务端二进制 | `idekube` 已在 FR-ADM-005、FR-NET-006、UC-010 等需求与用例中使用；按凭据划分后 CLI 只承载调用公开 API 的命令（及不需要任何平台凭据的开发者工具），歧义已经消除，改名的收益小于契约变更的成本 |
| C（否决）保留独立的 `idekube-snapshot-helper` 二进制与镜像 | 快照辅助实例与 supervisor 解耦 | 打包/上传与身份出示代码与 supervisor 的 RUNNING 快照路径完全相同，单独维护会重复代码；气隙环境多同步一个镜像；`cmd/`、镜像清单与 Agent 配置都要多维护一项 |
| **D（选定）** | 控制面一个二进制、多个子命令；agent、supervisor、CLI 各为独立二进制；快照辅助实例并入 supervisor；运维命令按凭据划分；散文与图中使用不带前缀的组件名 | 满足驱动 1~6；代价见“后果” |

## 决策

### 1. 二进制

`cmd/<binary>/` 的目录名 = 二进制名 = 镜像仓库名，一一对应；CLI 不发布镜像。

| 二进制 | 子命令 | 说明 |
|---|---|---|
| `idekube-platform` | 运行：`server`、`controller`、`gateway`、`all-in-one`（单进程运行 server + controller + gateway）；运维：`migrate`、`config validate`、`admin keys rotate` | 控制面唯一的二进制；不链接任何 Provider SDK（AC-PLG-002） |
| `idekube-agent` | 单角色，无运行子命令 | 运行时侧；RuntimeProvider 插件宿主（K8s Provider 内置） |
| `idekube-supervisor` | `run`（由 Provider 注入工作空间实例）、`snapshot`（快照辅助实例） | 静态链接（A-007） |
| `idekube` | `login`、`ws …`、`port-forward`、`plugin init`、`plugin conformance`、`admin <经公开 API 的子命令>`（如 `admin cluster/class/idp`，FR-ADM-005） | 用户与管理员 CLI |

### 2. 运维子命令按凭据划分

- 需要 DB、KEK 或某个二进制的配置文件的命令，归该二进制：
  - `idekube-platform migrate`（FR-ADM-007、NFR-OPS-003）；
  - `idekube-platform config validate`（FR-ADM-001、NFR-OPS-002）；
  - `idekube-platform admin keys rotate`（签名密钥泄露时的应急操作，含 `--revoke-all`，identity spec §9）。
- 只调用公开 API、以 PAT 或会话认证的命令归 `idekube`，与控制台走同一条授权与审计路径（ADR-0009、ADR-0017）。不需要 DB、KEK 或任何平台配置文件的开发者工具（`plugin init`、`plugin conformance`）同样归 `idekube`。
- 读取配置文件的其他二进制（如 `idekube-agent`）按同一规则提供自己的 `config validate`；本 ADR 不为此新增需求。

### 3. 快照辅助实例并入 supervisor

- 原“快照辅助实例”改由 `idekube-supervisor snapshot` 运行。辅助 Job（K8s：`idk-snap-<snapshotId>`，runtime spec §5.2）使用 Cluster 级 Provider 配置（`provider_config`）中的 supervisor 镜像（ADR-0018 §1）；不再有独立的快照辅助镜像，Agent 配置中也不再有单独的辅助镜像项（`snapshot.concurrency` 保留）。
- 协议与身份流程不变：辅助实例仍使用 `idk-workspace` ServiceAccount 与投射 token，由 Agent 经 `VerifyInstancePeer`（subject = snapshotId）校验后，才推送短期预签名 URL（ADR-0016 决策 1、runtime spec §5.2）。`runtime/interfaces.md` 不变。
- 打包/上传与身份出示代码由 `run`（RUNNING 快照路径）与 `snapshot` 共享。
- 术语“快照辅助实例 / 辅助 Pod”与指标标签 `subject=snapshot_helper` 保留：它们指运行角色，不指二进制。

### 4. 组件名

- 散文、架构图与时序图、日志 `component` 字段、进程装配目录 `internal/<component>/`，一律使用不带前缀的组件名：`server`、`controller`、`gateway`、`agent`、`supervisor`。
- 只有在指可执行文件、镜像或 Helm chart 时，才写完整二进制名，例如“gateway（`idekube-platform gateway`）”“`ghcr.io/idekube-project/idekube-agent`”。
- architecture §3 是这套命名的描述性权威来源；本 ADR 是其决策来源。

### 5. 镜像、容器内路径与 Helm chart

- **镜像**：`ghcr.io/idekube-project/<binary>`，共 3 个：`idekube-platform`、`idekube-agent`、`idekube-supervisor`；在 Helm values 中固定 tag。
- **容器内路径**：supervisor 拷进工作空间容器后保持原二进制名：`/.idekube/bin/idekube-supervisor`。
- **Helm chart**：chart 名与它部署的主二进制同名：`idekube-platform`、`idekube-agent`。Shard 的 Gateway 由哪个 chart 部署**不在本 ADR 决定**：Gateway 的部署形态已列入 Gateway 整体重审（ADR-0018 §14、OQ-047），届时 chart 名仍遵循本规则。
- **K8s 工作负载名**：由 chart fullname 派生为 `<release>-<component>`，PRD 不写死。

### 6. 官方外部插件

- 命名为 `idekube-plugin-<point>-<impl>`，对应源码目录 `plugins/<point>/<impl>/`，例如 `idekube-plugin-identity-ldap`、`idekube-plugin-crypto-vault`。可执行文件名与 Sidecar/远程模式下的 Service 名都使用该名字。
- 官方外部插件的构建入口，以及是否发布镜像，不在本 ADR 决定；第 5 条的 3 个镜像不含插件。

### 7. 短前缀（维持现状，仅登记）

| 用途 | 前缀 | 示例 |
|---|---|---|
| 平台在集群中创建的对象名（由 Provider 或 Agent 创建） | `idk-` | `idk-ws-<instanceId>`、`idk-vol-<volumeId>`、`idk-pull-<instanceId>`、`idk-snap-<snapshotId>`、`idk-workspace`、`idk-agent-leader`、`idk-agent-credential` |
| cookie / PAT | `idk_` | `idk_session`、`idk_refresh`、`idk_ws`、`idk_pat_` |
| K8s 标签键 | `idekube.io/` | `idekube.io/shard-id` |
| 环境变量 | `IDEKUBE_` | `IDEKUBE_IDENTITY_PROOF_FILE` |
| 指标 | `idekube_` | `idekube_runtime_agent_role` |
| 部署方创建的资源 | 由安装方式决定 | Helm 默认 namespace `idekube-ws-default`（ADR-0018 §2） |

## 后果

- **正面**：
  - 组件名、二进制、镜像、chart、`cmd/` 与 `internal/` 目录可以按规则对应；
  - 少一个二进制和镜像，快照打包与身份出示代码只有一份；气隙环境只需同步 3 个平台镜像；
  - CLI 不需要 DB、KEK 或平台配置文件；平台侧运维命令与用户命令不再混在一起。
- **负面**：
  - supervisor 承担 `run` 与 `snapshot` 两种运行模式，两者都必须满足静态链接（A-007）与“不持有凭据”（NFR-SEC-010）；
  - 平台侧运维命令不经公开 API 及其授权中间件，谁能执行它们取决于部署环境（谁能进入控制面运行环境、读取配置文件与 KEK）；
  - 0.3.4 文本中的旧名称需要一次性改正（见下）。
- **需同步的工件**（0.3.5）：architecture AP-5/§2/§3/§5；data-flow §1~§3；system-context §4；identity/tenancy/gateway spec 的“宿主进程”；identity spec §9；runtime spec §5.2/§6；plugin-framework spec §5/§7/§10；FR-ADM-007；NFR-OPS-002；AC-RT-011、AC-ADM-001、AC-PLG-002；implementation-plan §3、T-RT-05e、T-RT-06、T-STO-03c；traceability；README §7。
- **不受影响**：`runtime/interfaces.md`（只是打包方式变化，接口不变）；NFR-OPS-001 与 UC-003 中的 Gateway chart 描述（待 OQ-047）。

## 补充（0.3.6）：更正"接口不变"，子系统与模块名对应，指标命名，新增运维子命令

上游：评审发现 ARCH-021、ARCH-022、ARCH-039、PR-022、REL-033；用户 2026-10-15 裁决（supervisor 镜像默认跟随 Agent 发布版本；平台侧运维子命令必须写 L0）。

1. **更正 §后果"`runtime/interfaces.md` 不变"**：这一表述不成立。快照数据面所需的接口（辅助实例的注册主体、下行快照任务与预签名分片、上行进度与 checksum）在 0.3.5 之前就不存在，打包方式的变化不能作为"接口不变"的依据。该协议属于 Supervisor 身份引导的复核范围，登记为 OQ-055 第 1 项；连接方向在各文档中统一为"辅助实例主动连接 Agent 并 Register"（与 ADR-0016 决策 1 一致）。
2. **决策 3 中的镜像来源**以 ADR-0018 补充 0.3.6 §3 为准：辅助 Job 与工作空间注入都使用"该 Agent 发布版本对应的 supervisor 镜像"，`provider_config.supervisorImage` 只作可选覆盖。
3. **子系统名与模块目录**：子系统 `identity` 对应 `internal/core/iam`，`plugin-framework` 对应 `internal/core/plugin`，其余子系统名与模块目录同名（`tenancy`、`workspace`、`runtime`、`gateway`、`storage`、`scm`、`observability`）；`internal/core/db`、`internal/core/crypto` 为基础包（ADR-0020）。04 层文档目录名保持子系统名。
4. **指标命名**：`idekube_<subsystem>_<name>[_<unit>]`，其中 `<subsystem>` 取第 3 条的模块名（`iam`、`tenancy`、`workspace`、`runtime`、`gateway`、`storage`、`scm`、`observability`、`plugin`、`db`）或 `api`（HTTP/Connect 中间件）。0.3.6 已按此规则改名，例如 `idekube_agent_connected` → `idekube_runtime_agent_connected`、`idekube_shards` → `idekube_runtime_shards`、`idekube_workspaces` → `idekube_workspace_phase_current`、`idekube_cluster_health` → `idekube_runtime_cluster_health`。
5. **新增平台侧运维子命令** `idekube-platform admin preflight`（只读：检查 DB 连通、迁移版本、KeyProvider 健康），供 Helm pre-upgrade hook 在 KMS 不健康时阻止滚动升级（REL-033）。按决策 2 的凭据划分规则归 `idekube-platform`。
6. **运维子命令的审计**：会改变平台状态的运维子命令写 L0 本地审计文件（ADR-0014 补充 0.3.6、FR-ADM-008），§后果中"谁能执行它们取决于部署环境"的风险因此可追溯；执行者角色由 R-PA 兼任（system-prd §2）。

## 补充（0.3.7）：更正 `admin preflight` 的作用

上游：评审发现 REL-045（`reviews/2026-10-16-reliability-v0.3.6.md`）。本补充只追加；取代 0.3.6 补充第 5 条中"供 Helm pre-upgrade hook 在 KMS 不健康时阻止滚动升级"的表述。

- `idekube-platform admin preflight` 是只读的升级前检查（DB 连通、迁移版本、KeyProvider 健康），可由运维手动执行或作为可选的 Helm pre-upgrade hook；它**不能**阻止滚动重启：`helm rollback`、`helm upgrade --no-hooks`、`kubectl rollout restart` 与 compose/`all-in-one` 部署都绕过它。
- KMS 中断期间不减少可用副本的保证改由部署形态提供：server/controller/gateway 的 Deployment 使用 `maxUnavailable: 0`（`maxSurge ≥ 1`）；启动中尚未完成密钥加载的进程 `/readyz` fail-closed，新副本不就绪，滚动停滞，旧副本继续服务（NFR-SEC-002）。残余：非计划重启、单实例部署无法得到保证（FS-047）。紧急覆盖按 runbook 临时调大 `maxUnavailable` 或删除旧 Pod。
- 指标 `<subsystem>` 含 `db`（第 4 条）已与仓库 AGENTS.md 一致（AGENTS.md 已由用户同步）。

## 补充（0.5.0）：supervisor 的运行方式与 gateway 的进程构成

上游：所有者 issue #1、#2、#4（2026-10-16），[ADR-0023](ADR-0023-idekube-container-image-contract.md)、[ADR-0024](ADR-0024-supervisor-sidecar-and-workspace-secrets.md)、[ADR-0026](ADR-0026-gateway-envoy-and-authn-plugin.md)。本补充只追加。

1. `idekube-supervisor run` 改为以 K8s 原生 sidecar 运行在工作空间 Pod 中（使用 `idekube-supervisor` 镜像本身），不再拷入工作空间容器、不再作为 PID 1；决策 2 表中"由 Provider 注入工作空间实例"与"容器内路径 `/.idekube/bin/idekube-supervisor`"不再适用。驱动因素 3"静态链接（注入任意用户镜像）"随之不再是约束；supervisor 镜像需要包含 git 客户端（ADR-0024 后果，依赖须另行批准）。`snapshot` 子命令不变。
2. `idekube-platform gateway` 是 Gateway 副本中与 Envoy 同 Pod 运行的认证插件进程（`ext_authz`、本地 xDS、控制面同步、访问审计、隧道终结）；组件名仍为 `gateway`。Envoy 使用上游官方镜像，由平台固定版本（不属于本 ADR 的 3 个自有镜像）；`all-in-one` 与 Compose 部署需随附 Envoy。

## 补充（0.6.1）

- 补充第 2 条：`idekube-platform gateway` 的职责为 `ext_authz`、本地 xDS、控制面同步、访问审计与活动汇总；不再终结隧道（ADR-0031）。

## 补充（0.7.1）：`idekube-agent` 的子命令；镜像 tag 约定

上游：所有者 2026-10-31 裁决（变更请求 A5、B1）。本补充只追加，两条均为所有者批准的内容。

1. **`idekube-agent` 的子命令**（B1；决策 1 表中 `idekube-agent` 一行的"单角色，无运行子命令"superseded by [ADR-0035](ADR-0035-gateway-via-shard-agent.md) 决策 6）：同一镜像提供两个运行子命令——`idekube-agent run`（`agent` 容器：选主、控制面连接、Provider、`GatewayService` 中继与撤销推送）与 `idekube-agent issuer`（`issuer` 容器：只提供 `:22990` 的 `WorkloadIdentityService`）。ADR-0035 的"需同步的工件"漏列了本 ADR，本补充补上。镜像数不变（仍为 3 个）。
2. **镜像 tag 约定**（A5；细化决策 5 的"在 Helm values 中固定 tag"）：
   - git tag `vX.Y.Z` → CI 推送 3 个镜像 `ghcr.io/idekube-project/<binary>:vX.Y.Z`（tag 保留 `v` 前缀）；两个 chart 的 `version` 与 `appVersion` 随之同步（`version` 为 `X.Y.Z`，`appVersion` 为 `vX.Y.Z`）。
   - chart 的 `image.tag` 为空时回落到 `appVersion`；空值与 `latest` 被拒绝（已实现：`deploy/helm/*/values.yaml`）。
   - 何时开始向 ghcr 发布由所有者另定；当前尚未发布，CI 的发布作业未实现（implementation-plan T-OPS-03）。

需同步的工件：architecture §3（镜像段）、implementation-plan T-BASE-09 与 T-OPS-03、traceability §5.21。

## 补充（0.7.2）：控制台嵌入 `idekube-platform`；`idekube-agent` 的两个工具子命令（proposed；0.7.3 decided，见补充 0.7.3）

上游：所有者 2026-10-31 的技术选择（变更请求 0.7.2 A9）。本补充只追加；第 1 条为所有者批准的裁决，第 2 条中子命令的位置与名称由所有者授权作者决定，标 proposed（OQ-101）。

1. **控制台托管**（所有者 2026-10-31 批准）：控制台前端的构建产物以 Go 的 `embed` 打进 `idekube-platform`，与单二进制（决策 1）一致，`all-in-one` 开箱即用，不新增镜像。`idekube-platform` 的 Dockerfile 增加 Node 构建阶段；未构建前端时 `go build` 嵌入一个占位页，后端开发不依赖 Node 工具链（architecture §8）。
2. **`idekube-agent` 的工具子命令**（0.7.2 proposed；0.7.3 decided，OQ-101；不新增镜像）：
   - `idekube-agent preflight`：安装者以**自己的** kubeconfig 运行（本地二进制或 `docker run ghcr.io/idekube-project/idekube-agent:<tag> preflight`），以 SubjectAccessReview 核对 Agent、`idk-workload`、`idk-gateway` 与其他主体在 Shard namespace 与集群级的权限（runtime spec §6 的安装自检）。Agent 自己没有 SubjectAccessReview 权限（ADR-0035 决策 4：没有任何集群级权限），所以"检查其他主体的权限"不能由 Agent 或 Helm hook 完成（hook 的 ServiceAccount 需要 ClusterRole）。放在 `idekube-agent` 而不是 `idekube-platform admin preflight`，因为 Kubernetes 客户端只进 `idekube-agent`（implementation-plan §6.1，所有者 2026-10-31 批准的依赖范围）。
   - `idekube-agent netprobe`：NetworkPolicy 生效探测的探测 Pod 的入口（ADR-0029 决策 2 的生效自检）。探测 Pod 使用 Agent 自己的镜像与这个子命令，不使用第三方镜像（如 busybox，GPL）。
   - 二者都不改变决策 1 中 `idekube-agent` 的角色（运行子命令仍为 `run` 与 `issuer`，补充 0.7.1）。

需同步的工件：architecture §3/§8、runtime spec §6、implementation-plan（T-UI、T-RT-09、T-BASE-09）、README §5（OQ-101）。

## 补充（0.7.3）：`idekube-agent preflight`/`netprobe` decided（OQ-101，所有者 2026-10-31 批准）

上游：所有者 2026-10-31 裁决。本补充只追加。

1. 补充 0.7.2 第 2 条按原文接受，由 proposed 改为 decided。
2. **发布**：发布流水线（implementation-plan T-OPS-03）为 `idekube-agent` 提供 linux/darwin（amd64/arm64）二进制，供安装者以自己的 kubeconfig 在本地运行 `preflight`。
3. **在此之前的安装文档**：写明以 `docker run` 挂载 kubeconfig 运行 `idekube-agent preflight`，并写明限制：依赖外部认证插件（kubeconfig 中的 `exec`）的 kubeconfig（如 EKS、GKE）在容器中不可用。

需同步的工件：runtime spec §6、implementation-plan T-RT-09/T-OPS-01/T-OPS-03、README §5（OQ-101）。
