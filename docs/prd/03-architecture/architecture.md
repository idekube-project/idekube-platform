# 系统架构（C4 L2）

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 系统架构 |
| 状态 | Review |
| 版本 | 0.7.3 |
| 最后更新 | 2026-10-31 |
| 上游依赖 | [system-context.md](system-context.md), [../02-domain/domain-model.md](../02-domain/domain-model.md), [../02-domain/state-machines.md](../02-domain/state-machines.md), [../01-requirements/non-functional-requirements.md](../01-requirements/non-functional-requirements.md), [adr/](adr/README.md), [ADR-0019](adr/ADR-0019-binaries-and-naming.md), [ADR-0020](adr/ADR-0020-module-dependency-direction.md) |

> 0.7.3 变更（所有者 2026-10-31 批准 OQ-098~101，记录性修订）：§3 `idekube-agent preflight`/`netprobe` decided（OQ-101）；§9 声明式 subject 作用域（OQ-098，附加实现要求：解析器对一条消息中同一种类的全部值批量查询）与幂等指纹（OQ-099）decided，ADR-0039 accepted（OQ-100）。
> 0.7.2 变更（所有者 2026-10-31 裁决与已批准的 MS-00 审查修复）：§3/§8 控制台以 `embed` 打进 `idekube-platform`、不用 UI 组件库、CLI 只支持粘贴 PAT（ADR-0019 补充 0.7.2）；`idekube-agent preflight`/`netprobe`（proposed，OQ-101）；§9 认证、授权、审计、事务、幂等行按已批准的修复更新（Principal 的 `Kind` 与 `Unrestricted`、资源的 Team 从存储解析、subject 兜底、授权完成之前的失败审计、流式方法的注册规则、提交结果未知、幂等键按主体划分），并引用 proposed 的声明式 subject（OQ-098）、流式写模型（ADR-0039，OQ-100）与幂等指纹（OQ-099）；§9.1 新增 `auth.trustedProxyHeader`（所有者批准），`db.listenDsn` 改名为 `db.directDsn`（OQ-094 decided）。
> 0.7.1 变更（MS-00 收尾，所有者 2026-10-31 裁决）：§3 `idekube-agent` 的 `run`/`issuer` 子命令与镜像 tag 约定（ADR-0019 补充 0.7.1）；§9 错误码按标准 HTTP 映射与 code/reason 对照表（ADR-0008 补充 0.7.1）、幂等中间件在 `internal/apiserver`（ADR-0020 补充 0.7.1，proposed）、批量 RPC 的中间件模式（ADR-0038，proposed）；新增 §9.1 进程级配置与行为（`server.*`、实例名、SIGHUP、运维监听）。
> 0.7.0 变更（所有者 2026-10-18 裁决"按 realm 隔离"，ADR-0037）：§5 回调接口与向下调用服务接口的示例删除 `IdentityLinkGuard`（随跨身份源自动关联删除）。
> 0.6.3 变更（所有者 2026-10-17 裁决 3，ADR-0035）：agent 容器行与模块调用规则改为 Gateway 经 Agent leader 中继、Agent 无任何集群级权限、`issuer` 容器；授权行的 principal 集合更新；§开放问题更新。
> 0.6.1 变更（所有者裁决 10~12）：Gateway 部署在其 Shard 所在集群并直连 Supervisor 入口，删除认证插件的隧道终结与 Agent 的反向隧道端点（ADR-0031）；灾备行改为档 A、世代变更不自动作废会话（ADR-0022 补充 0.6.1、ADR-0033）。
> 0.6.0 变更（所有者 2026-10-21 裁决，ADR-0028~0030）：AP-1 的回退处置改为自动的世代变更；§2 图中 Gateway 只连接 Supervisor 入口、Agent ↔ Supervisor 为 Shard CA 的 mTLS；§4 数据面降级：Supervisor 故障即该工作空间入口不可用；§7 扩展点删除 `ide.provider.v1`（ADR-0007 补充 0.6.0）；§10 Gateway 行删除动态模块；§11 取舍表增加 Supervisor 入口代理与 Shard CA。
> 0.5.0 变更（所有者 issue #1~#6，ADR-0022~0027）：AP-1 写明不使用 CRD；AP-5 中 supervisor 不再须静态链接（以原生 sidecar 运行）；§2/§3 Gateway 改为 Envoy + 认证插件、工作空间 Pod 改为"Supervisor sidecar + idekube-container 主容器"、SSH 经 443 的 WebSocket、Agent 主动连接 Supervisor 且无集群级权限；§4 数据面降级的第 3 项改为 Gateway 上报的活动；§8/§10 Gateway 选型改为 Envoy；§9 机密规则按类型投递；新增 §9 的灾备行。
> 0.4.0 变更：§5 回调接口增加 `WorkspaceImpactReader`，iam 的 `RevocationWriter` 由 tenancy/workspace 在事务内向下调用（ADR-0020 补充 0.4.0）；§8 事件写明 outbox 消费者三类（ARCH-072）；§9 授权改为"每个 RPC 恰好一个授权声明"（用户裁决 5），事务行增加批量管理操作的明文例外（用户裁决 4）；请求主机只在可信代理来源上取自转发头（REL-072）。
> 0.3.9 变更：§3 `all-in-one` 按请求主机分流控制台与 gateway 流量（REL-058）；§5 依赖图补上 gateway → runtime 的 Shard 读取边（ARCH-071 (2)）与 db 规格的位置（ARCH-066）；§6 事件机制写明提交水位游标（ARCH-065）。
> 0.3.8 变更：§5 依赖图增加生成层 `internal/gen`、`shard_leases` 与写回谓词归 db、工作空间访问 token 的签发编排归 gateway 模块（`WorkspaceAccessIssuer`）、同层边 `gateway → observability/service`、事件载荷由 proto 定义（ADR-0020 补充 0.3.8，ARCH-054/057/061/062）；§6 controller 行的租约语句改由 db 提供。
> 0.3.7 变更：§5 删除不存在的"admin 模块"（各管理 RPC 由所属模块实现，处理器装配在组装层，ARCH-052）；依赖图写明 L0 内部顺序与 observability 的库/服务拆分、Notifier 的投递路径（ADR-0020 补充 0.3.7，ARCH-044）。
> 0.3.6 变更：§3 supervisor 镜像默认跟随 Agent 发布版本、新增运维子命令 `admin preflight`（ARCH-022、REL-033）；§5 增加模块依赖方向（ADR-0020，ARCH-020/031）；§7 插件宿主表统一（ARCH-038）；§9 授权增加 IMPLICIT 类与工作空间访问 token 的 scope，幂等键归 `internal/core/db`。

## 1. 架构原则

| # | 原则 | 来源 |
|---|---|---|
| AP-1 | **单一真相源**：PostgreSQL 是所有控制面状态的唯一权威，**不使用任何 CRD**（0.5.0，所有者确认）；Runtime 中的对象是派生运行时资源，可由对账重建，删除只依据 DB 中的删除依据（ADR-0027）；DB 回退后由数据库世代变更自动处置并按范围对账（ADR-0030，取代 ADR-0022 的恢复模式） | ADR-0004, ADR-0022, C-005 |
| AP-2 | **期望 / 观察分离 + 协调循环**：API 只写期望状态；Controller 推进观察状态 | ADR-0006 |
| AP-3 | **出站连接**：运行时与工作空间侧组件主动连接控制面；控制面不持有集群凭据 | ADR-0001, C-006 |
| AP-4 | **核心只依赖接口**：Provider/IdP/Store/SCM/Sink 皆为扩展点；核心编译不依赖具体实现 | ADR-0007, INV-PLG-001 |
| AP-5 | **模块化单体，可拆分部署**：控制面只有一个二进制 `idekube-platform`，以子命令运行三个角色（`server`/`controller`/`gateway`，`all-in-one` 在单进程内合并运行）；模块间通过接口调用，角色间通过 gRPC + DB。`agent` 与 `supervisor` 是独立二进制（`idekube-agent`、`idekube-supervisor`）：agent 部署在运行时侧并链接 Provider SDK（如 `k8s.io/client-go`），而控制面二进制不得链接（INV-PLG-001、AC-PLG-002）；supervisor 以 K8s 原生 sidecar 运行在工作空间 Pod 中（0.5.0，ADR-0024；不再注入任意用户镜像，A-007 已被取代）。命名规则见 ADR-0019 | 简单性与可扩展性平衡；ADR-0019 |
| AP-6 | **默认拒绝、最小权限** | NFR-SEC-003/005 |
| AP-7 | **失败是一等公民**：每个过渡态有超时，每个外部调用有幂等键与重试策略 | NFR-AVL-005/007 |

## 2. 容器图

```mermaid
flowchart TB
  subgraph Clients[客户端]
    WEB[Web 控制台 SPA]
    CLI[idekube CLI]
    BROWSER_IDE[浏览器 IDE]
    SSHC[SSH 客户端]
  end

  subgraph ControlPlane[控制面（可多副本，K8s 或 VM）]
    SERVER["server<br/>(无状态, N 副本)<br/>REST/Connect API · IAM · Tenancy · Workspace API ·<br/>SCM · Admin · 状态订阅 · 静态控制台"]
    CTRL["controller<br/>(N 副本, 按 Shard 连接亲和分片 + 全局 leader)<br/>Workspace Reconciler · Scheduler · Archiver ·<br/>GC · Audit Dispatcher · Invariant Checker ·<br/>Agent 连接终结点"]
    PG[(PostgreSQL<br/>真相源 + outbox)]
    OBJ[(对象存储<br/>快照/归档)]
    KMSX[(KeyProvider<br/>文件/KMS)]
    PLG_EXT["外部插件进程<br/>(可选: LDAP IdP, 自定义 Sink…)<br/>gRPC"]
  end

  subgraph Cluster1[运行时 Cluster（每个集群一套）]
    subgraph Shard1["Shard（每 Cluster ≥ 1 个；统一分区单元：1 个 Provider 作用域 = 1 个 namespace，ADR-0011/0018）"]
      GW["gateway（每 Shard 一个逻辑 Gateway, N 副本；ADR-0026）<br/>Envoy：TLS · HTTP/WS 反代 · 运维访问日志<br/>认证插件：ext_authz · 本地 xDS · 路由/撤销缓存 ·<br/>撤销推送（会话守卫在 Supervisor） · 本地审计文件 (ADR-0014)"]
      AGENT["agent（每 Shard 一组：活跃 + 可关闭的备用，本地选主）<br/>RuntimeProvider 插件宿主 (K8s Provider 内置)<br/>· 本 Shard 实例/卷编排 · 状态上报 · 主动连接各 Supervisor ·<br/>Shard 工作负载 CA（签发 sidecar 证书，ADR-0028）"]
      subgraph WS1[工作空间 Pod/实例（同 Shard 的各 Team 共用 namespace，按 Team 标签隔离）]
        SUP["supervisor（原生 sidecar，ADR-0024/0029）<br/>工作空间入口 :22998（mTLS · Gateway 证书 · 会话守卫）·<br/>仓库克隆 · RUNNING 快照 · 带外文件管理 ·<br/>端口发现 · 健康观察 · 任务投递"]
        MAIN["workspace 主容器（idekube-container 镜像，ADR-0023）<br/>startup.sh → supervisord：nginx :80 · sshd + websocat :2222 ·<br/>code-server / Jupyter / noVNC / ttyd · 用户进程"]
      end
      PV[(持久卷)]
    end
  end

  WEB -->|HTTPS JSON| SERVER
  CLI -->|HTTPS JSON / PAT| SERVER
  BROWSER_IDE -->|HTTPS/WSS| GW
  SSHC -->|SSH over WSS :443| GW
  CLI -->|WSS tunnel| GW

  SERVER <--> PG
  CTRL <--> PG
  SERVER -->|LISTEN/NOTIFY 状态变化| PG
  SERVER <-->|gRPC| PLG_EXT
  CTRL <-->|gRPC| PLG_EXT
  SERVER <--> KMSX
  CTRL <--> KMSX

  AGENT -->|出站 gRPC 双向流<br/>RuntimeAgentService| CTRL
  GW -->|出站 gRPC: Shard 配置 · 本 Shard 路由 · JWKS · 审计补传| SERVER
  GW -->|mTLS Pod IP:22998（互相校验实例证书与 Gateway 证书；同一集群内直连，ADR-0031/0035）| SUP
  SUP -->|loopback：nginx :80 / 端口 / :2222| MAIN
  AGENT -->|mTLS :22999：SupervisorService| SUP
  SUP -->|CSR + 投射 token：WorkloadIdentityService| AGENT
  AGENT -->|集群原生 API| WS1
  AGENT -->|快照上传/下载| OBJ
  SUP -.共享卷 · 网络命名空间 · 平台钩子.- MAIN
  WS1 --- PV
```

## 3. 容器职责

| 组件 | 二进制 / 子命令 | 状态 | 扩展方式 | 关键依赖 |
|---|---|---|---|---|
| **server** | `idekube-platform server` | 无状态（会话以 DB + 签名 JWT 维持）；本地审计文件为冗余副本（ADR-0014） | 水平副本，任意负载均衡 | PostgreSQL、KeyProvider、IdP、SCM |
| **controller** | `idekube-platform controller` | 无本地持久状态（本地审计文件为冗余副本）；运行中状态可从 DB 重建 | 水平副本：每个 Shard 的活跃 Agent 连接落到某副本 → 该副本通过 `shard_leases`（带 epoch）成为该 Shard 的协调者（ADR-0018）；全局任务（调度、`shardId` 为空的工作空间、GC/归档扫描/审计投递/IdP 目录同步、Cluster 健康派生）由 leader election 的单实例执行或按 Team 哈希分片（P2）；孤儿卷 GC 由该 Shard 的租约持有者执行 | PostgreSQL、Agent 连接 |
| **gateway** | `idekube-platform gateway`（认证插件进程，与固定版本的上游 Envoy 同 Pod，ADR-0026） | 每个 Shard 一个逻辑 Gateway（ADR-0011）；路由表、JWKS 与撤销在插件内存缓存，Envoy 配置经插件的本地 xDS；本地审计文件为其强制审计层并向 server 补传（ADR-0014），除此之外无状态 | 每个 Shard 内水平副本，无会话粘性；部署在 Shard 所在 Cluster 内（0.6.1，ADR-0031），用户入口由部署方提供 | server（Shard 配置、路由推送、审计补传；出站）；到工作空间 Pod 的集群内网络 |
| **agent** | `idekube-agent`（独立二进制，含 K8s Provider；子命令 `run` 与 `issuer`，分别运行在 Agent Pod 的 `agent` 与 `issuer` 容器，ADR-0035 决策 6、ADR-0019 补充 0.7.1；工具子命令 `preflight`（安装者以自己的 kubeconfig 运行的权限自检）与 `netprobe`（NetworkPolicy 生效探测 Pod 的入口），0.7.2 提出、0.7.3 decided，OQ-101） | 无业务持久状态（对账时从集群读取）；仅自身凭据存于 Shard namespace 的 Secret | **每 Shard 一组**：1 活跃 + 可关闭的备用，Shard 内本地选主（K8s Lease），权限限定在 Shard namespace（ADR-0018） | 集群 API（限本 namespace；无任何集群级权限，0.6.3 删除可选的只读 nodes，ADR-0035）；为本 Shard 的 Gateway 中继 `GatewayService` 并推送撤销（0.6.3）；Pod 内分为 `agent` 与 `issuer` 两个容器（签发与控制分离）、对象存储、controller |
| **supervisor** | `idekube-supervisor run`（工作空间 Pod 的原生 sidecar，0.5.0，ADR-0024；0.6.0 起同时是工作空间入口代理，ADR-0029，并以 Shard CA 证书与 Agent 做 mTLS，ADR-0028）；`idekube-supervisor snapshot`（快照辅助实例：辅助 Job 使用同一 supervisor 镜像，ADR-0019）；镜像默认为该 Agent 发布版本对应的 `idekube-supervisor`，`provider_config.supervisorImage` 只作可选覆盖（ADR-0018 补充 0.3.6 §3） | 无持久状态（标记文件写在工作空间卷中） | 每实例 1 个；每个辅助 Job 1 个 | 被本 Shard 的 agent 连接 |
| **Web 控制台** | 由 server 静态托管：构建产物以 Go `embed` 打进 `idekube-platform`（0.7.2，所有者 2026-10-31 批准，ADR-0019 补充 0.7.2），未构建前端时嵌入占位页 | — | — | server API |
| **CLI** | `idekube`（只调用公开 API；不发布镜像，ADR-0019） | 本地配置文件 | — | server、gateway |
| **外部插件进程** | 任意；官方外部插件为 `idekube-plugin-<point>-<impl>`（ADR-0019） | 自管 | — | 由 server/controller/agent 按扩展点调用 |

`idekube-platform all-in-one` 在单进程内运行 server + controller + gateway 的认证插件（开发与小规模部署；gateway 服务唯一 Cluster 的 `default` Shard），并需要随附一个 Envoy 进程（Compose 中为独立服务，0.5.0）；共用一个监听时按请求的主机名精确分流：只有 `auth.consoleUrl` 的主机进入控制台与 `/api`、`/auth/*`（请求主机默认只取 `Host`/`:authority`，只在可信代理来源上采用转发主机头，0.4.0，ADR-0021 补充 0.4.0），Shard 入口主机进入 gateway，未知主机返回 404 而不落到控制台（0.3.9，ADR-0021 补充 0.3.9，REL-058）。平台侧运维子命令（`idekube-platform migrate status|up`、`idekube-platform config validate`、`idekube-platform admin keys rotate`、`idekube-platform admin preflight`、`idekube-platform admin outbox unregister-consumer`（0.4.0））需要 DB、KEK 或平台配置文件，归 `idekube-platform`，会改变状态的子命令写 L0 本地审计（FR-ADM-008）；CLI `idekube` 只承载经公开 API 的命令，以及不需要任何平台凭据的开发者工具（`plugin init`、`plugin conformance`）（ADR-0019 决策 2）。

本表是组件、二进制与子命令命名的描述性权威来源，决策见 [ADR-0019](adr/ADR-0019-binaries-and-naming.md)：散文与图中使用不带前缀的组件名，只有指可执行文件、镜像或 Helm chart 时才写完整二进制名。

镜像：每个二进制一个镜像仓库 `ghcr.io/idekube-project/<binary>`，共 3 个（`idekube-platform`、`idekube-agent`、`idekube-supervisor`；CLI 不发布镜像），在 Helm values 中固定 tag（0.7.1，所有者 2026-10-31 批准：git tag `vX.Y.Z` → 镜像 tag `vX.Y.Z`，chart 的 `version` 与 `appVersion` 随之同步；`image.tag` 为空时回落到 `appVersion`，拒绝空值与 `latest`；何时开始发布由所有者另定，ADR-0019 补充 0.7.1）；Helm chart 与其部署的主二进制同名（`idekube-platform`、`idekube-agent`；Gateway 的部署形态待 OQ-047）（[ADR-0019](adr/ADR-0019-binaries-and-naming.md)）。

## 4. 控制面 / 数据面划分

| 面 | 包含 | 特性 |
|---|---|---|
| **控制面** | server、controller、PostgreSQL、agent 的编排部分 | 低流量、强一致、可短暂不可用（NFR-AVL-002） |
| **数据面** | gateway（每 Shard）、supervisor、IDE、工作空间进程、持久卷、对象存储传输 | 高流量、必须在控制面不可用时继续工作 ≥ 15 min |

数据面对控制面的依赖被限制为：
1. Gateway 的**路由表**（增量推送 + 本地缓存 + 周期全量）。
2. Gateway 的**认证密钥**（JWKS 缓存，access token ≤ 15 min；控制面不可用时允许使用已签发 token 直到过期 + 15 min 宽限 [Assumption]）。
3. Gateway 上报的**活动**（0.5.0 取代 Supervisor 心跳；控制面不可用期间每个工作空间只保留最近值，恢复后上报，不触发无活动停止）；0.6.0 起 IDE、端口、SSH 与 CLI 隧道流量经该工作空间的 Supervisor 入口（ADR-0029）：Supervisor 故障期间该工作空间的入口不可用（kubelet 重启 sidecar 后恢复），进程与数据不受影响，不影响其他工作空间；Supervisor 的证书在本 Shard 的 Agent 可达时续签，与控制面无关。
4. Gateway 的**访问审计补传**（先写本地审计文件，控制面不可用期间累积，恢复后补传，ADR-0014）。

## 5. 模块分解（server / controller 内部）

```mermaid
flowchart LR
  subgraph server[server 进程]
    HTTP[HTTP/Connect 入口<br/>认证中间件 · 授权中间件 · 审计中间件 · 限流]
    IAM[iam 模块]
    TEN[tenancy 模块]
    WSAPI[workspace API 模块]
    SCMM[scm 模块]
    SUB[状态订阅 SSE/WS]
    HTTP --> IAM & TEN & WSAPI & SCMM & SUB
  end
  subgraph controller[controller 进程]
    AGENTEP[Agent 连接终结点<br/>RuntimeAgentService]
    RECON[Workspace Reconciler]
    SCHED[Scheduler]
    ARCH[Archiver / Restorer]
    GC[GC]
    AUDITD[Audit Dispatcher]
    NOTIF[Notifier（邮件 / Webhook；IDE 内通知交 Shard 持有者投递）]
    INVC[Invariant Checker]
    METER[Usage Meter]
    ROUTES[Route Publisher → Gateway]
  end
  subgraph shared[共享库（两进程内嵌）]
    REPO[Repository 层<br/>team_id 强制]
    EVENTS[Outbox / 事件总线]
    PLUGINS["Plugin Points（组装层注入）"]
    CRYPTO[Crypto / KeyProvider]
  end
  server --> shared
  controller --> shared
```

模块依赖方向（ADR-0020）：

```mermaid
flowchart BT
  GEN["internal/gen（proto 生成代码：API、插件接口、outbox 事件载荷）"]
  DB["db（Tx · Repository 基类 · TenantScope · Actor · outbox 表与提交水位游标 · leases 与 shard_leases · 租约写回谓词 · 幂等键；规格见 04-subsystems/db）"] --> GEN
  CRY["crypto（经注入的 KeyProviderClient 取 KEK）"] --> DB
  OBSL["observability 库（指标 · 日志 · 追踪 · Auditor · 本地审计文件 · 健康）"] --> CRY
  PLG["plugin（Point · 装饰器）"] --> OBSL
  IAM[iam] --> PLG
  TEN[tenancy] --> IAM
  RT[runtime] --> TEN
  SCM[scm] --> TEN
  STO[storage] --> RT
  WS[workspace] --> STO
  WS --> SCM
  GWM["gateway（控制面侧 GatewayService · WorkspaceAccessIssuer）"] --> WS
  OBSS["observability/service（Audit Dispatcher · Ingest · Query · Usage Meter · Notifier）"] --> WS
  GWM --> OBSS
  GWM -.->|"Shard 读取（WorkspaceAccessIssuer，0.3.8 起；0.3.9 勘误补图）"| RT
  ASM["组装层 internal/{server,controller,gateway,agent,supervisor}<br/>Connect/HTTP 处理器装配（只解码、授权、映射错误）"] --> GWM
  ASM --> OBSS
```

箭头表示"依赖"；上层可以依赖下层，下层需要上层能力时，由发起调用的下层模块定义回调接口（如 tenancy 的 `WorkspaceUsageCounter`/`WorkspaceImpactReader`、runtime 的 `RuntimeEventSink`/`ShardLossHandler`、storage 的 `WorkspaceReader`、iam 的 `MappingApplier`），上层实现，组装层注入；只需通知时走 outbox 事件。上层在自己的事务中向下调用的服务接口（如 iam 的 `RevocationWriter`（0.7.0 删除 `IdentityLinkGuard`，ADR-0037），runtime 的 `LockForBinding`、`LockShardStatus`）不是回调接口（0.4.0，ADR-0020 补充 0.4.0）。CI 以导入环与层次检查强制执行（T-BASE-07c）。

生成层 `internal/gen` 位于 L0 之下，任何模块都可依赖；outbox 事件的载荷由 proto 消息定义，生产者与消费者只依赖生成代码，因此下层模块订阅上层事件不产生导入边（0.3.8，ADR-0020 补充 0.3.8 §6/§7）。同层模块之间只允许声明过的单向边，目前只有 `gateway → observability/service`（`AuditIngest`）。工作空间访问 token 的签发编排是 gateway 模块的应用服务 `WorkspaceAccessIssuer`，处理器只调用它（ADR-0020 补充 0.3.8 §9）。

L0 内部也有方向（0.3.7，ADR-0020 补充）：`db` ← `crypto` ← observability 库 ← `plugin`；`db` 需要审计时（`GlobalScope` 的使用审计）经自己定义的回调接口 `db.ScopeAuditHook`，由组装层接到 `Auditor`。observability 的服务部分（Dispatcher、Ingest、Query、Usage Meter、Notifier）位于 L6，宿主 `audit.sink.v1` 与 `notify.notifier.v1` 两个扩展点。不存在独立的"admin 模块"：各管理 RPC 由所属模块实现（如 `UserAdminService` 属 iam、`PlatformAdminService` 属 tenancy、`ClusterService` 属 runtime），Connect 处理器在组装层装配（ARCH-052）。

模块间调用规则：
- server 模块之间只能通过**领域服务接口**（含发起方定义的回调接口）调用，禁止跨模块直接访问他方表（Repository 按模块划分，ADR-0020）。
- server 与 controller 之间**不直接 RPC**；通过 DB 状态 + outbox 事件 + `LISTEN/NOTIFY` 唤醒。
- Gateway 经本 Shard Agent leader 的中继调用 `GatewayService`（server 提供，以 Agent 凭据鉴权、按 Shard 限定；0.6.3，ADR-0035）获得本 Shard 的配置、路由与 JWKS，并补传本地审计事件；controller 通过 outbox 发布路由变化 → server 按 Shard 推送。

## 6. 水平扩展策略

| 组件 | 扩展模型 | 瓶颈与对策 |
|---|---|---|
| server | 纯无状态；SSE 订阅连接按副本分布，状态变化经 `LISTEN/NOTIFY` 广播到所有副本 | `LISTEN/NOTIFY` 连接数：每副本 1 条；通知 payload 只含 ID，副本回查 |
| controller | **连接亲和分片（按 Shard，ADR-0018）**：某 Shard 的活跃 Agent 连接到哪个副本，该副本经 `internal/core/db` 的租约语句以条件 UPDATE 取得 `shard_leases(shard_id, agent_instance_id, local_term, holder_id, epoch, expires_at)`（0.3.8 起该表归 db，ADR-0020 补充 0.3.8 §1）并协调该 Shard 上的全部工作空间；副本崩溃 → Agent 重连到其他副本 → 同一 Agent 快速重新获取（epoch 加 1）。全局任务由单 leader（`global_lease`）执行 | 单 Cluster 的热点通过多 Shard 分散到多个副本（多 Shard 为 P2，OQ-045）；epoch 作为 fencing 令牌防止停顿的旧副本越权 |
| gateway | 按 Shard 部署（ADR-0011；0.5.0 由 ADR-0026 确认，OQ-047 只余"一个部署服务多个 Shard"），每个 Shard 内 L4 负载均衡、多副本（每副本 Envoy + 认证插件，ADR-0026）；SSH over WebSocket 亦无状态（每连接独立认证）；C-015 下 Gateway 总数 ≤ 20 × `maxShardsPerCluster` | Gateway 与其 Shard 同集群，Agent 不在 Gateway 的流量路径上（0.6.1，ADR-0031）；单个 Shard 的 Gateway 故障只影响该 Shard（FS-028） |
| agent | 每 Shard 一组（1 活跃 + 可关闭的备用，本地选主）；每个 Agent 只 list/watch 本 Shard namespace 内的对象（用户裁决 OQ-042：缓解 API Server 负载与事件处理积压） | 单 Shard 规模上限 `maxInstancesPerShard`（NFR-SCA-006）；切换后 Agent 重连各 Supervisor 由并发上限与退避约束（0.5.0 起无 Register，不经 kube-apiserver） |
| PostgreSQL | 垂直 + 读副本（读 API）；热表按 `team_id` 前导索引为分片预留 | 见 NFR-SCA-005 |

## 7. 插件机制（概要，详见 ADR-0007 与 04-subsystems/plugin-framework）

```mermaid
flowchart LR
  CORE[核心模块] -->|只拿到已包装的客户端接口| REG["Point（各进程组装层显式注册，ADR-0015）"]
  REG -->|builtin: 直接 Go 接口| B1[OIDC IdP]
  REG -->|builtin| B2[Local IdP]
  REG -->|builtin| B3[S3 SnapshotStore]
  REG -->|builtin| B4[GitHub SCM]
  REG -->|external: gRPC + handshake| E1[LDAP IdP 进程]
  REG -->|external| E2[Kafka AuditSink 进程]
  AGENT[idekube-agent] -->|builtin| K8S[Kubernetes RuntimeProvider]
  AGENT -->|external gRPC| VM[acme-vm RuntimeProvider 进程]
```

| 扩展点 | 宿主进程 | 基数 | MVP 内置实现 |
|---|---|---|---|
| `identity.provider.v1` | server（登录）；controller（仅目录同步方法，ADR-0013） | MANY | local, oidc |
| `runtime.provider.v1` | agent | ONE（每 Agent） | kubernetes |
| `storage.snapshotstore.v1` | server（Store 配置校验与测试）+ controller（元数据/GC）+ agent（数据面与预签名）（ADR-0007 补充 0.3.6） | MANY | s3 |
| `scm.provider.v1` | server | MANY | github, gitlab, generic-git |
| `audit.sink.v1` | controller | MANY | database, stdout（本地审计文件 L0 为核心内建、恒开，不是插件，ADR-0014） |
| `notify.notifier.v1` | controller | MANY | ide（经 Supervisor，best-effort） |
| ~~`ide.provider.v1`~~ | 0.6.0 删除（ADR-0007 补充 0.6.0，ARCH-095）：入口种类改为平台内置目录 `workspace.entryKinds` | — | — |
| `scheduler.scorer.v1` | controller | MANY | capacity, affinity |
| `crypto.keyprovider.v1` | server/controller | ONE | file |
| `authz.hook.v1`（P2） | server | MANY | — |

## 8. 技术选型（假设，见 ADR）

| 方面 | 选型 | ADR |
|---|---|---|
| 语言 | Go 1.27（`go.mod` 固定 `go 1.27`；模块 `github.com/idekube-project/idekube-platform`） | C-012（用户 2026-10-10 确认） |
| API | protobuf 定义；Connect 协议同时提供 gRPC / gRPC-Web / HTTP+JSON；OpenAPI 由 proto 生成 | ADR-0008 |
| 数据库 | PostgreSQL 14+，迁移工具内置 | ADR-0004 |
| 事件 | 事务 outbox 表（db 所有，领域与审计事件同表）+ `LISTEN/NOTIFY` 唤醒；消费者分三类（0.4.0，db spec §4.3 登记表）：持久游标（单运行者，提交水位游标）、广播读取者（每副本内存位置，过期回退全量快照）、唤醒型（只收 NOTIFY）；认领式队列用 `FOR UPDATE SKIP LOCKED`；撤销条目不经 outbox（同事务写入）；外部总线（NATS/Kafka）为可选 Sink | ADR-0004（补充 0.3.9、0.4.0） |
| 控制面内部 RPC | 无（通过 DB）；Agent/Gateway/插件通过 gRPC | ADR-0006 |
| 插件 | builtin 由各进程组装层显式注册 + 外部 gRPC（handshake 协商）；proto 生成的装饰器对两者统一施加超时/熔断/指标/trace | ADR-0007, ADR-0015 |
| Gateway | Envoy 数据面 + 自研认证插件（`ext_authz` gRPC over UDS、本地 ADS）；上游为各实例的 Supervisor 入口，会话守卫在 Supervisor（ADR-0029）；0.5.0 取代自研 Go 反代 | ADR-0026（取代 ADR-0005 决策 4） |
| 前端 | SPA：Vue 3 + Vue Router + Vite + TypeScript（pnpm、Node 24），由 server 同源托管；API 客户端由 proto 生成（ADR-0008）。用户 2026-10-10 裁决 OQ-024，与仓库 AGENTS.md 一致。0.7.2（所有者 2026-10-31 批准）：构建产物以 Go 的 `embed` 打进 `idekube-platform`（单二进制、`all-in-one` 开箱即用；Dockerfile 增加 Node 构建阶段；未构建前端时 `go build` 使用占位页）；MS-01 的控制台不使用 UI 组件库，手写少量基础组件；依赖版本见 implementation-plan §6.1（`vue` 3.5、`vue-router` 4.x、`vite` 8、`typescript` 6.0.3） | ADR-0019 补充 0.7.2 |
| CLI 登录 | 0.7.2（所有者 2026-10-31 批准）：MS-01 只支持粘贴 PAT（输入不回显），凭据存为 `~/.idekube/` 下权限 0600 的文件，不使用系统钥匙串；浏览器登录流程以后再加 | — |

## 9. 跨切面

| 关注点 | 方案 |
|---|---|
| 认证 | 中间件解析 Cookie 会话 / Bearer PAT / 服务凭据 → `Principal{type, kind, id, unrestricted, scopes, subjectRef}`（0.7.2，已批准的修复：`kind` 为服务凭据种类，须等于 service 声明的 principal；`unrestricted` 只对会话为 true，其余凭据只有 `scopes` 中的权限，为空即无任何权限，ADR-0017 补充 0.7.2） |
| 授权 | 每个 RPC 恰好一个授权声明（0.4.0，用户裁决 5，ADR-0017 补充 0.4.0）：面向用户主体的 RPC 声明一个 `permission` 注解（TEAM 类、PLATFORM 类或 IMPLICIT 类，FR-TEN-003/020），服务身份的服务在 service 级声明一个 `principal`（0.6.3：`AGENT`/`AGENT_REGISTRATION`/`SHARD_AGENT`/`WORKLOAD`，`GATEWAY` 为传输层校验的 Gateway 证书，ADR-0017 补充 0.6.3；限定在凭据的 `subjectRef`）；PRD 声明的固定领域授权规则在领域服务内执行；中间件解析资源 `teamId`（0.7.2，已批准的修复：只有创建与列表类 RPC 可取请求中的 Team（`apiserver.TeamResource`），操作已有资源的 RPC 只从请求取资源 ID、Team 与 owner 从存储查出（`apiserver.StoredResource`），注册时检查），按有效基础角色、附加角色与平台角色的权限并集判定，资源门对任何来源都生效；服务身份 RPC 的 `subjectRef` 限定目前由处理器调用 `RequireSubject` 或显式 `SubjectNotRequired`，否则写 RPC 提交前以 `INTERNAL` 回滚、读与流的 `Send` 被拒绝（运行时兜底），声明式注解 `(idekube.subject)` 0.7.3 decided（OQ-098，所有者 2026-10-31 批准；T-BASE-15a 实现后取代运行时兜底，解析器对一条消息中同一种类的全部值批量查询，ADR-0017 补充 0.7.3）；默认拒绝（ADR-0009、ADR-0017 含补充 0.3.6）；工作空间访问 token 带 `scope ∈ {full, team-ports}`（INV-IAM-007）；信任锚类权限只属于 platform-admin |
| 审计 | 分层持久化（ADR-0014）：中间件在事务提交前写 outbox（强制审计层），提交后追加本地审计文件（0.7.2：追加等待受 `observability.audit.localFile.appendTimeout` 约束）；认证之后、授权完成之前的任一步失败也记 FAILURE 或 DENIED（0.7.2，已批准的修复）；流式方法须声明 `NO_SIDE_EFFECTS`，否则注册失败（已批准的修复），有写操作的流式方法按 ADR-0039（0.7.3 accepted，OQ-100）；Gateway 以本地审计文件为强制审计层并补传；Dispatcher 投递到外部 Sink；强制审计层写失败则操作失败（fail-closed） |
| 事务 | 一个 RPC = 一个事务，由中间件持有（领域服务经 `apiserver.NewJoiningTxRunner` 加入）；提交不随请求取消、以 `db.session.statementTimeout` 为界，结果未知（`db.ErrCommitOutcomeUnknown`）时返回 `UNAVAILABLE/UNAVAILABLE`、不记 FAILURE（0.7.2，已批准的修复，ADR-0008 补充 0.7.2）；流式方法的逐消息事务见 ADR-0039（0.7.3 accepted）；明文例外（0.4.0，用户裁决 4，ADR-0004 补充 0.4.0 第 4 条）：对一组工作空间逐个执行同一命令的批量管理 RPC 与批量系统命令按"每个工作空间一个短事务"执行（各自写审计、可部分成功并返回逐项结果、按幂等子键可重放；批量 RPC 在中间件中的执行方式见 ADR-0038，0.7.1 proposed）；数据库会话设置空闲事务、语句与锁等待超时（db spec §4.5）；Provider 调用等副作用**不**在事务内，由 controller 异步执行 |
| 幂等 | 写 RPC 支持 `Idempotency-Key`（24 h；去重表、`db.IdempotencyStore` 与过期清理归 `internal/core/db`，中间件位于 `internal/apiserver`，ADR-0020 补充 0.7.1 第 2 条，0.7.2 decided；0.7.2 已批准的修复：键按主体划分（主键 `(principal_id, key)`），客户端的键不得含 `/`（`INVALID_ARGUMENT/INVALID_ARGUMENT`）；0.7.2 提出、0.7.3 decided：指纹以 HMAC 计入机密字段，OQ-099，ADR-0008 补充 0.7.2；同一键用于不同请求 → `ALREADY_EXISTS/IDEMPOTENCY_KEY_REUSED`；不缓存一次性明文，响应含机密时重放返回 `FAILED_PRECONDITION/IDEMPOTENCY_RESPONSE_NOT_STORED`，NFR-SEC-010）；controller → Provider 调用以 `instanceId`/`volumeId` 为幂等键 |
| 错误码 | 统一 `code`（gRPC status）+ `reason`（如 `QUOTA_EXCEEDED`）+ `details`；PRD 写作 `CODE/REASON`；HTTP 映射为 Connect 与 `google.api.http` 的标准映射（`FAILED_PRECONDITION` → 400，409 只对应 `ALREADY_EXISTS` 与 `ABORTED`），客户端按 reason 区分；各 reason 的 code 见 ADR-0008 补充 0.7.1 的对照表（0.7.1，所有者 2026-10-31 批准） |
| 配置 | 文件 + env + `--set`（优先级 `--set` > `IDEKUBE_*` 环境变量 > 文件 > schema 默认值）；JSON Schema（`deploy/config/idekube-platform.schema.json`，由 `internal/config` 的配置模型生成，`idekube-platform config validate` 离线校验）；DB 中的动态配置；进程级的键与行为见 §9.1 |
| 机密 | 信封加密：KeyProvider 提供 KEK，每条机密独立 DEK；落地规则见 NFR-SEC-010：工作空间机密在 DB 中加密，投递时按类型只出现在实例作用域的 K8s Secret 中，经 `secretKeyRef` 或 tmpfs 文件只提供给需要它的容器，从不进入 Pod 对象的值、ConfigMap、持久卷与快照（0.5.0，所有者 issue #2，ADR-0024 决策 5） |
| 灾备 | 档 A：PostgreSQL 定期基础备份 + WAL 归档 PITR，由部署方提供，RPO ≤ 5 min、RTO ≤ 4 h（0.6.1，所有者裁决 12，ADR-0022 补充 0.6.1；同步备库 deferred）；数据库身份变化或强证据时自动世代变更：读取方全量重读、撤销回灌、基于时间的删除顺延、删除按 Shard/Store 对账后自动恢复；会话不自动作废，是否全员重新登录由管理员以 `admin recovery revoke-sessions` 决定（ADR-0033）；回退到旧状态时运维显式声明恢复点；支持 PITR 与逻辑恢复（ADR-0030） |

### 9.1 进程级配置与行为（0.7.1 补记，所有者 2026-10-31 批准写入已实现的键与行为）

默认值与校验以 `deploy/config/idekube-platform.schema.json` 为权威；各子系统自己的键在其 spec 的配置小节（db spec §5、observability spec §7、identity spec §6、plugin-framework spec §7）。

```yaml
server:                       # API 监听（server 与 all-in-one 的 Connect API，日后也承载控制台）；其超时同样用于运维监听
  listen: ":8080"
  readHeaderTimeout: 10s      # 读取请求头的时限，须为正
  idleTimeout: 120s           # 空闲 keep-alive 连接的保持时长，须为正
  shutdownTimeout: 30s        # 收到 SIGTERM/SIGINT 后等待进行中的请求完成的时长，到期关闭连接
auth:
  trustedProxies: []          # 可信反向代理的 CIDR，见 identity spec §6
  trustedProxyHeader: x-forwarded   # 0.7.2（所有者 2026-10-31 批准，ADR-0021 补充 0.7.2）：x-forwarded | forwarded；来自可信代理的请求只读这一族转发头，另一族完全忽略、不回退；env IDEKUBE_AUTH_TRUSTED_PROXY_HEADER
controller:
  globalLease: { ttl: 15s, renewInterval: 5s }   # global_lease，见 db spec §5
observability:
  metrics: { listen: ":9090" } # 运维监听，见 observability spec §7
```

- **实例名**：每个进程的实例名取主机名（K8s 中即 Pod 名），不设配置键；用作 `global_lease` 的副本标识、本地审计文件名中的 `<instance>` 与日志字段。
- **运维监听**：每个进程在 `observability.metrics.listen` 上同时提供 `/metrics`、`/healthz` 与 `/readyz`，并在启动较慢的步骤（如迁移）之前打开，探针在启动期间就能得到回答；角色启动之前 `/readyz` 失败。
- **SIGHUP**：按同样的来源（文件、`IDEKUBE_*` 环境变量、`--set`）重新读取配置，只应用 `observability.logging.level`；其他键的变化需要重启；新配置不合法时保持当前级别并记错误日志。进程启动时即注册 SIGHUP，启动期间收到它不会终止进程。
- **Helm**：`idekube-platform` chart 由 `ports` 设置 `server.listen` 与 `observability.metrics.listen`，由审计卷设置 `observability.audit.localFile.dir`，由 Secret 引用设置 `db.dsn` 与 `db.directDsn`（0.7.2 由 `db.listenDsn` 改名，Helm 值 `database.listenDsnSecret` 随之改为 `database.directDsnSecret`，T-BASE-14a），并在 `plugins` 前加上 `file` KeyProvider；在 chart 的 `config` 中设置这些键会使渲染失败。

## 10. 关键权衡（摘要，详见 ADR）

| 决策 | 替代 | 为何这样选 |
|---|---|---|
| Agent 出站连接 | 控制面持 kubeconfig 直连 | C-006 NAT/防火墙；最小化控制面持有的凭据 |
| PostgreSQL 真相源而非 CRD | CRD + operator | C-005 非 K8s 部署；跨集群一致性 |
| 模块化单体 + 角色 | 微服务拆分 | 团队规模与运维成本；边界由模块接口保持，日后可拆 |
| ~~自研 Gateway~~ → Envoy + 自研认证插件（0.5.0，ADR-0026） | 自研 Go 反代 / Nginx | 所有者裁决（issue #4）；协议边角交给 Envoy，身份、授权、审计与路由决定集中在插件；SSH 改为 WebSocket 透明转发；0.6.1 删除 tunnel 模式（ADR-0031） |
| Supervisor 为带外数据操作 sidecar（0.5.0，ADR-0024） | PID 1 注入任意镜像（0.4.0） | 所有者裁决（issue #2）；主容器保留镜像自身入口，Agent 无集群级权限 |
| Supervisor 同时是工作空间入口代理（0.6.0，ADR-0029） | Gateway 直达主容器（0.5.0） | 所有者裁决 7；主容器服务不对 Pod 外暴露、Gateway 能确认上游身份、会话守卫不依赖实验性组件；代价是 sidecar 成为该工作空间入口的单点 |
| Shard 工作负载 CA + 投射 token 离线证明（0.6.0，ADR-0028） | 每实例 Secret + 证书固定（0.5.0）、HKDF 派生、SPIRE、K8s CSR API | 所有者裁决 1；新 leader 不读每实例 Secret、Agent 无 Secret list/watch、无集群级权限 |
| 模板 × WorkspaceClass 正交组合（0.5.0，ADR-0025） | 镜像放进 class / 仓库任意指定镜像 | 所有者裁决（issue #3）；版本化、可弃用、能力校验 |
| 连接亲和分片 | 单 leader controller | 单 leader 在 20 Cluster × 250 工作空间时成为瓶颈；分片自然且无需额外协调服务 |
| 每 Shard 一个 Gateway（ADR-0011） | 集中 Gateway / 每 Cluster 一个 Gateway / 全局前置代理 | 用户裁决；延迟、网络可达性、DNS/证书与故障域按 Shard 独立 |
| Shard 为统一分区单元：一个 namespace + 一组主备 Agent + 一个 Gateway（ADR-0018） | 每 Cluster 一组 Agent / Agent 分片独立于 Gateway Shard / Agent 组内部哈希分片 / 每 namespace 注册为独立 Cluster | 用户裁决（OQ-041~043）；单 Agent 的 list/watch 与事件处理规模按 Shard 收敛；故障域、凭据、租约、对账按 Shard 隔离；代价是弱隔离与每 Shard 一套 Gateway |
| 无匿名访问（ADR-0012） | Team 开关的 public 端口 / 签名分享链接 | 用户裁决；每次访问可归因，去掉 Gateway 旁路 |
| IdP 单向拉取同步（ADR-0013） | SCIM 推送 / 仅登录时同步 | 用户裁决；出站拉取适配内网 IdP，停用延迟有界 |
| 审计三层 + 按生产者确定强制审计层（ADR-0014） | 只有 outbox / 外部 Sink 同步强制 | 用户裁决；fail-closed 代价小，Gateway 降级期不丢审计 |

## 11. 开放问题

- OQ-015：**已裁决（decided, 2026-10-10）**——每个 Cluster 可能需要多个 Shard，每个 Shard 一个 Gateway，见 ADR-0011；Shard 语义细节见 OQ-028。
- OQ-016：**已裁决（decided，所有者 issue #4，0.5.0）**——Envoy + 自研认证插件（ADR-0026）。
- OQ-041~043：**已裁决（decided, 2026-10-10）**——Shard 为 Cluster 的统一分区单元，备用 Agent 可关闭；驱动为 API Server 负载与事件处理；弱隔离、一个 Shard 一个 namespace（ADR-0018）。
- OQ-044（decided；0.6.3 所有者裁决"Agent 只有 namespace 内的权限"，ADR-0035）；OQ-045（decided）：多 Shard 在 MS-02；OQ-046（decided）：Agent 与工作空间同处 Shard namespace；OQ-047（decided）：接受每 Shard 一套 Gateway 的运维代价。
- OQ-024：**已裁决（decided, 2026-10-10）**——前端为 Vue 3 + Vue Router + Vite + TypeScript（§8）。
- OQ-053：**CRD 部分已裁决（decided，所有者 issue #5，0.5.0）**——不使用 CRD（ADR-0022）；RPO/RTO 与复制要求见 OQ-066（0.6.1 decided：档 A，档 B deferred），恢复期间的可用性见 OQ-067。
- OQ-054 / OQ-055（closed）：Gateway 整体重审与 Supervisor 身份复核已由 ADR-0026/0024/0028/0029/0035 给出机制；OQ-072/073/075/076 均已裁决。
