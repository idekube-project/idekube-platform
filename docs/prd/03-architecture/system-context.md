# 系统上下文（C4 L1）

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 系统上下文 |
| 状态 | Stable |
| 版本 | 0.6.6 |
| 最后更新 | 2026-10-18 |
| 上游依赖 | [../01-requirements/system-prd.md](../01-requirements/system-prd.md), [../00-vision/constraints.md](../00-vision/constraints.md), [../02-domain/domain-model.md](../02-domain/domain-model.md) |

> 0.6.3 变更（所有者 2026-10-17 裁决 1/3）：TB1 → TB2 改为 Gateway 只连接本 Shard Agent 的中继、Agent 只有 namespace 内权限（ADR-0035）；TB3 改为 `:22998` mTLS；path 模式为无门槛的已知限制（OQ-073）；PostgreSQL 行删除"短期凭据失效"残留（ARCH-107 (2)）并加入对账前拒绝启动（ADR-0036）。
> 0.6.1 变更（所有者裁决 10）：Gateway 部署在其 Shard 所在集群内并直连 Supervisor 入口，只向外拨号连接控制面；用户到 Gateway 的入站路径由部署方提供；tunnel 模式删除（ADR-0031）。
> 0.6.0 变更（所有者 2026-10-21 裁决 1/4/7，ADR-0028~0030）：信任边界图与规则按"Gateway 只连接 Supervisor 入口（TLS + 实例身份）""Agent ↔ Supervisor 为 Shard CA 的 mTLS"改写（ARCH-091 C1/C2）；TB3 → 任何删除工作空间 token；PostgreSQL 回退的处置改为自动的世代变更。
> 0.5.0 变更（所有者 issue #1/#2/#4/#5，ADR-0022~0026）：Gateway 为 Envoy + 认证插件，全部入口只经 443（SSH over WebSocket）；Gateway 直达工作空间主容器（idekube-container），Supervisor 为 sidecar、由 Agent 主动连接；TB2 → TB3 的机密投递改为实例作用域的 Secret；TB3 → 任何不再经 Supervisor 通道；工作空间之间的浏览器隔离在 subdomain 模式下由 Fetch Metadata/`Origin` 校验提供；PostgreSQL 行补充灾备与恢复模式。
> 0.3.9 变更：§4 单机变体写明主机名规范化比较与按主机分流（REL-058，ADR-0021 补充 0.3.9）。
> 0.3.8 变更：§3 增加"浏览器侧控制台 ↔ 工作空间入口"边界：控制台主机与工作空间入口不重叠、host-only `__Host-` 会话 cookie、Gateway 转发前剥离平台 cookie 与凭据头（REL-049，ADR-0021）；§4 单机与单集群变体注明该约束。
> 0.3.7 变更：新增外部系统"邮件服务器（SMTP）"（FR-OBS-010）；KMS 中断期间的升级保护改为 `maxUnavailable=0` 加启动中副本 fail-closed（REL-045）；TB3 → 任何的写法改为经 Agent 本地通道、以实例身份证明认证（ARCH-047）；增加工作空间之间浏览器隔离的现状（REL-040）。

## 1. 上下文图

```mermaid
flowchart TB
  subgraph Users[人类角色]
    DEV[开发者<br/>R-DEV / R-TM]
    TA[Team 管理员 / Owner<br/>R-TA / R-TO]
    PA[平台管理员<br/>R-PA]
    AUD[审计员<br/>R-PAU / R-TAU]
  end

  subgraph System[IDEKube Platform 系统边界]
    CP[控制面<br/>API / 控制器 / 控制台]
    GW[Gateway<br/>Envoy + 认证插件<br/>工作空间流量接入（仅 443）<br/>每 Shard 一个]
    AG[Runtime Agent + Supervisor<br/>每个 Shard（一个 namespace）一组 Agent]
  end

  subgraph External[外部系统]
    IDP[(企业身份源<br/>OIDC / LDAP / SAML / GitHub OAuth)]
    SCM[(SCM 服务<br/>GitHub / GitLab / 自托管 Git)]
    K8S[(承载集群<br/>Kubernetes / Docker / VM 平台)]
    DB[(PostgreSQL)]
    S3[(对象存储<br/>S3 兼容)]
    REG[(容器镜像仓库)]
    OBSX[(外部可观测 / 审计系统<br/>Prometheus / Loki / SIEM)]
    KMS[(密钥管理<br/>可选 KMS)]
    SMTP[(邮件服务器<br/>SMTP，可选)]
  end

  DEV -->|浏览器 / CLI / SSH| CP
  DEV -->|IDE / 端口 / SSH over WebSocket（443）| GW
  TA -->|浏览器 / CLI| CP
  PA -->|浏览器 / CLI / Helm| CP
  AUD -->|浏览器 / API| CP

  CP <-->|OIDC/SAML/LDAP 认证| IDP
  CP <-->|OAuth / 仓库元数据 / Webhook| SCM
  CP <-->|读写真相源| DB
  CP -->|指标 / 日志 / 审计投递| OBSX
  CP <-->|信封加密主密钥| KMS
  CP -->|通知邮件（FR-OBS-010）| SMTP
  AG -->|出站 gRPC 流（命令 / 状态）| CP
  AG -->|创建 / 销毁实例与卷| K8S
  AG -->|快照上传 / 下载| S3
  K8S -->|拉取镜像| REG
  GW -->|TLS 直连工作空间入口（Supervisor :22998）<br/>同一集群内，ADR-0031| AG
  GW -->|Shard 配置 / 路由表 / JWKS / 审计补传| CP
```

## 2. 外部系统与接口契约

| 外部系统 | 方向 | 协议 | 系统依赖程度 | 不可用时的行为 |
|---|---|---|---|---|
| 企业身份源 | 出站 | OIDC (OAuth2 + JWT)、SAML 2.0、LDAP(S)、GitHub/GitLab OAuth2 | 登录必需 | 该 IdP 登录不可用，其他 IdP 与已有会话不受影响（FR-PLG-005） |
| SCM 服务 | 出站 | HTTPS REST（GitHub/GitLab API）、Git over HTTPS/SSH、入站 Webhook（P1） | 创建含仓库的工作空间必需 | 仓库上下文解析失败 → 允许以 `generic-git` 方式降级；已运行工作空间不受影响 |
| 承载集群 | 入站（Agent 出站连接） | gRPC over TLS（Agent ↔ 控制面）；Agent 内部使用集群原生 API | 工作空间运行必需 | 该 Shard 的 Agent `UNREACHABLE`（其他 Shard 不受影响）；运行中实例继续（UC-014） |
| PostgreSQL | 出站 | PostgreSQL wire protocol over TLS | 控制面必需（唯一事实来源，不使用 CRD，ADR-0022） | 控制面只读/不可用；Gateway 降级继续服务（NFR-AVL-002）；回退或从备份恢复 → 自动的世代变更（读取方全量重读、删除按范围对账后恢复、对账前拒绝该 Shard 上的新建/启动/恢复；不自动作废会话，FR-ADM-009，ADR-0030/0033/0036） |
| 对象存储 | 出站（Agent 侧） | S3 API | 快照/归档必需 | 快照与归档失败并重试；启停不受影响（除 ARCHIVED 恢复） |
| 容器镜像仓库 | 集群侧 | OCI Distribution | 启动必需 | `ImagePullFailed` |
| 可观测/审计系统 | 出站 | Prometheus 拉取、OTLP、Webhook/Syslog/Kafka（审计 Sink）；节点日志代理采集本地审计文件 | 非必需 | 本地缓冲（本地审计文件 + outbox），恢复后补发（审计 at-least-once，ADR-0014） |
| KMS | 出站 | 云 KMS API / Vault Transit / 本地密钥文件 | 启动必需（解封数据密钥） | 控制面启动失败（fail-closed）；运行中进程使用内存中的 DEK 缓存与签名私钥继续服务；Helm 以 `maxUnavailable: 0` 滚动，新副本无法加载密钥即不就绪，因此升级、回滚与 rollout restart 只会停滞、不会减少可用副本；`admin preflight` 只是可选的升级前检查（0.3.7 更正，REL-045；NFR-SEC-002，FS-047） |
| 邮件服务器（SMTP） | 出站 | SMTP（STARTTLS/TLS） | 非必需（0.3.7，FR-OBS-010） | 通知邮件有界重试后记录失败并计指标；事件仍在控制台与审计中可见 |

## 3. 信任边界

```mermaid
flowchart LR
  subgraph TB0[不可信：互联网 / 企业内网用户]
    U[浏览器 / CLI / SSH 客户端]
  end
  subgraph TB1[平台控制面信任域]
    API[API Server]
    CTRL[Controller]
    GWY[Gateway]
    PG[(DB)]
  end
  subgraph TB2["每个 Shard 的运行时信任域（一个 namespace，ADR-0018）"]
    AGENT[Runtime Agent（活跃 + 可选备用）]
    subgraph TB3[工作空间信任域（每个工作空间独立）]
      SUP[Supervisor（入口代理 + 带外操作）]
      WSC[用户代码 / IDE（主容器，只经 loopback 被 SUP 访问）]
    end
  end
  U -->|TLS + 会话/PAT| API
  U -->|TLS（443）+ 工作空间 cookie / Bearer；SSH 经 WebSocket，端到端以公钥认证| GWY
  GWY -->|mTLS 到 :22998（Shard CA：互相校验实例证书与 Gateway 证书）| SUP
  GWY -->|mTLS 到 :22991（Gateway 证书）中继 GatewayService| AGENT
  SUP -->|loopback| WSC
  AGENT -->|token + TLS（按 Shard 签发）出站| CTRL
  AGENT -->|mTLS 到 :22999（Shard CA，校验实例证书）| SUP
  SUP -->|CSR + 投射 ServiceAccount token（离线校验，issuer 容器 :22990）| AGENT
  WSC -. 不可直接访问 .-> API
  WSC -. 默认拒绝 .-> TB1
```

| 边界 | 规则 |
|---|---|
| TB0 → TB1 | 所有请求必须认证（除登录页与健康检查外）；工作空间流量没有任何匿名例外（C-016，ADR-0012）；限流；审计 |
| TB1 → TB2 | 控制面**从不**主动连接集群；所有命令通过 Agent 建立的流下发（INV-RT-006）；Agent 凭据按 Shard 签发，只能上报和接收本 Shard 的数据，命令带 epoch（INV-IAM-006、INV-RT-009）。Gateway 属平台信任域，按 Shard 部署在该 Shard 所在的运行时 Cluster 内（ADR-0011；0.6.1 起为唯一部署形态，ADR-0031），0.6.3 起部署在本 Shard 的 namespace、**不连接控制面**，只经本 Shard Agent leader 的中继访问 `GatewayService`（ADR-0035，取代 ADR-0031 决策 3 中"Gateway 向外拨号"的推论）：运行时侧只有 Agent 向外拨号；Gateway 以本 Shard CA 签发的证书认证，按 Shard 的数据限定执行在 Agent 凭据上（INV-IAM-006）；工作空间不能访问 Gateway 的管理端口；Gateway 的出站只允许到本 Shard 工作空间 Pod 的 `22998`、本 Shard Agent 的 `22990`/`22991` 与 DNS；Agent 只有 Shard namespace 内的权限，无任何集群级权限（NFR-SEC-011），Agent 或其签发容器失陷的影响以本 Shard 为界（ADR-0035 决策 6）；用户到 Gateway 443 入口的路径由部署方提供（ADR-0031 决策 3） |
| TB2 → TB3 | Agent 对本 Shard 的工作空间拥有创建/销毁权，不读取其文件内容（快照由 Supervisor sidecar/辅助实例执行并经预签名 URL 上传，Agent 只编排；Store 不支持预签名时 Agent 只做字节中转）；Agent 主动连接各实例的 Supervisor，以 Shard 工作负载 CA 签发的短期证书做 mTLS 相互确认（ADR-0028；证书只签发给经 Provider 离线校验了投射 ServiceAccount token 的实例，不以 Pod IP 为依据）；工作空间 Pod 只能访问 Agent 的证书签发端口（`22990`，只接受 CSR 与工作负载证据），不能访问其他端口，Agent 的指标与健康端口只对监控 namespace 开放，生产构建无调试端点；工作空间机密按类型只出现在实例作用域的 Secret 中，经 `secretKeyRef` 或 tmpfs 文件只提供给需要它的容器，sidecar 的私钥与证书只在 sidecar 内（0.6.0，NFR-SEC-010、INV-RT-007/008）；工作空间 Pod 的入站只允许本 Shard Gateway 到 Supervisor 入口 `22998`、本 Shard Agent 到 `22999` 与 `22998`，主容器的服务不对 Pod 外开放（ADR-0029；节点与 hostNetwork 来源的残余风险见 NFR-SEC-004）；Agent 在 Shard namespace 外没有任何权限（NFR-SEC-011） |
| TB3 ↔ TB3（同一 Shard namespace 内，0.3.4） | 同一 Shard 的各 Team 共用一个 namespace（用户裁决 OQ-043 弱隔离）：隔离依赖按 Team 标签的 NetworkPolicy（工作空间之间互访一律拒绝）与 Provider 层引用校验（INV-RT-011）；前提是该 namespace 由平台独占——除 Agent 外无人可 create pods、get/list secrets、exec，安装时自检（NFR-ISO-003） |
| TB3 → 任何 | 工作空间内代码视为**不可信**：工作空间主容器以容器内 root 运行（PSS `baseline`，可用时 user namespace，ADR-0023），不持有任何平台或集群 API 的凭据（0.6.0 删除工作空间 token：需要平台 API 时由用户自行使用 PAT，与外部客户端相同）；主容器与 sidecar 共享网络命名空间，主容器内的进程可以连到 sidecar 的端口，但拿不出 Gateway 或 Agent 的证书（`:22998` 与 `:22999` 均为 mTLS，0.6.3 起 Gateway 来源不再以主容器也可见的上游令牌证明，ADR-0035 决策 3），sidecar 拒绝这类请求（ADR-0029、ADR-0028）；sidecar 视主容器写入共享卷的内容为不可信输入（符号链接规则，ADR-0024 补充 0.6.0 §3）；网络默认拒绝访问控制面与其他工作空间（NFR-SEC-004） |
| TB3 ↔ TB3（浏览器侧，0.3.7；0.5.0 改写） | subdomain 模式下每个工作空间与端口是独立的源，`idk_ws` 为 host-only cookie，认证插件拒绝跨源的非导航请求、`Origin` 不符的 WebSocket 握手与跨源的非 GET 导航（FR-NET-013，ADR-0026 决策 6）；path 模式所有工作空间同源，**不提供**该隔离，作为已知限制记录、不设确认门槛（OQ-073 decided，0.6.3）；控制台始终在独立域名（ADR-0021），不受影响 |
| 浏览器侧：控制台 ↔ 工作空间入口（0.3.8） | 控制台会话只在控制台主机上可用：控制台主机不等于任何 Shard 的 `pathHost`、不等于也不位于任何 `workspaceDomain` 之下（写入与启动时校验）；会话 cookie 为 host-only 且带 `__Host-` 前缀；Gateway 转发到工作空间前剥离平台 cookie 与携带平台凭据的 `Authorization` 头（NFR-SEC-009、INV-IAM-008、ADR-0021，REL-049）。工作空间之间的浏览器隔离不在本边界内（见上一行） |
| TB3 → 互联网 | 默认允许出站（可按 Team 限制，NFR-SEC-004） |

## 4. 部署拓扑变体

| 变体 | 说明 | 适用 |
|---|---|---|
| **单集群合一** | 控制面、Gateway、Agent 与工作空间在同一 K8s 集群；一个 `default` Shard，Gateway 直连工作空间入口（0.6.1 起唯一方式，ADR-0031），用户经部署方提供的 443 入口访问 | MVP 默认、小团队 |
| **控制面独立 + 多运行时集群** | 控制面在管理集群或 VM；N 个运行时集群；每个 Cluster 划分 ≥ 1 个 Shard，每个 Shard 是一个 namespace，内有一组 Agent（活跃 + 可关闭的备用）与一个 Gateway（部署在该 Cluster 内并直连工作空间入口，用户经部署方提供的 443 入口到达，ADR-0031），每个 Shard 有自己的工作空间域与 DNS（ADR-0011/0018；多 Shard 为 P1/MS-02（0.6.3 更正），OQ-045） | 企业多区域、跨可用区/网段的大集群；对象过多导致单个 Agent 事件处理变慢的超大集群（OQ-042） |
| **运行时集群在控制面无法访问的网络中**（C-006，0.6.1） | 同"控制面独立 + 多运行时集群"，但控制面无法主动连到运行时集群：只有 Agent 向外拨号连接控制面，Gateway 经本 Shard Agent 中继（0.6.3，ADR-0035）；用户到集群内 Gateway 的 443 入站路径由部署方提供（集群负载均衡、带 passthrough 的 Ingress、DMZ 中的 TCP 转发、VPN 等，须满足 ADR-0031 决策 3 的要求）；运行时集群不能接受任何来自用户网络的入站时不受支持（所有者裁决 10） | NAT/防火墙后的运行时集群 |
| **单机 Docker** | `idekube-platform all-in-one` + Docker Provider（P1；子命令归属见 ADR-0019）；控制台与工作空间入口即使共用一台主机，也必须使用不同的主机名（path 模式的 `pathHost` 不能等于控制台主机，比较前规范化，ADR-0021 与补充 0.3.9）；单一监听按主机名精确分流，未知主机不落到控制台 | 开发、演示 |
| **气隙** | 同上任意变体，但镜像仓库、对象存储、IdP 全部内网 | 合规环境 |

## 5. 关联

- 容器级分解见 [architecture.md](architecture.md)。
- 关键流程见 [data-flow.md](data-flow.md)。
- 关键决策：ADR-0001（Agent 出站模式）、ADR-0005（Gateway 接入）、ADR-0026（Envoy + 认证插件，0.5.0）、ADR-0028（Shard 工作负载身份，0.6.0）、ADR-0029（Supervisor 入口代理，0.6.0）、ADR-0022（不使用 CRD 与灾备）、ADR-0030（数据库世代与自动恢复，0.6.0）、ADR-0023/0024（镜像契约与 Supervisor sidecar）、ADR-0011（Gateway 分 Shard）、ADR-0018（Shard 统一分区：namespace + 主备 Agent + Gateway）、ADR-0012（无匿名访问）、ADR-0014（审计分层）。
