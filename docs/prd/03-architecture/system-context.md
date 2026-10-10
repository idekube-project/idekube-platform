# 系统上下文（C4 L1）

| 项目 | 值 |
|---|---|
| 标题 | IDEKube Platform 系统上下文 |
| 状态 | Draft |
| 版本 | 0.3.5 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [../01-requirements/system-prd.md](../01-requirements/system-prd.md), [../00-vision/constraints.md](../00-vision/constraints.md), [../02-domain/domain-model.md](../02-domain/domain-model.md) |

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
    GW[Gateway<br/>工作空间流量接入<br/>每 Shard 一个]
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
  end

  DEV -->|浏览器 / CLI / SSH| CP
  DEV -->|IDE / 端口 / SSH 流量| GW
  TA -->|浏览器 / CLI| CP
  PA -->|浏览器 / CLI / Helm| CP
  AUD -->|浏览器 / API| CP

  CP <-->|OIDC/SAML/LDAP 认证| IDP
  CP <-->|OAuth / 仓库元数据 / Webhook| SCM
  CP <-->|读写真相源| DB
  CP -->|指标 / 日志 / 审计投递| OBSX
  CP <-->|信封加密主密钥| KMS
  AG -->|出站 gRPC 流（命令 / 状态）| CP
  AG -->|创建 / 销毁实例与卷| K8S
  AG -->|快照上传 / 下载| S3
  K8S -->|拉取镜像| REG
  GW -->|转发到实例 Supervisor<br/>direct 或经 Agent tunnel| AG
  GW -->|Shard 配置 / 路由表 / JWKS / 审计补传| CP
```

## 2. 外部系统与接口契约

| 外部系统 | 方向 | 协议 | 系统依赖程度 | 不可用时的行为 |
|---|---|---|---|---|
| 企业身份源 | 出站 | OIDC (OAuth2 + JWT)、SAML 2.0、LDAP(S)、GitHub/GitLab OAuth2 | 登录必需 | 该 IdP 登录不可用，其他 IdP 与已有会话不受影响（FR-PLG-005） |
| SCM 服务 | 出站 | HTTPS REST（GitHub/GitLab API）、Git over HTTPS/SSH、入站 Webhook（P1） | 创建含仓库的工作空间必需 | 仓库上下文解析失败 → 允许以 `generic-git` 方式降级；已运行工作空间不受影响 |
| 承载集群 | 入站（Agent 出站连接） | gRPC over TLS（Agent ↔ 控制面）；Agent 内部使用集群原生 API | 工作空间运行必需 | 该 Shard 的 Agent `UNREACHABLE`（其他 Shard 不受影响）；运行中实例继续（UC-014） |
| PostgreSQL | 出站 | PostgreSQL wire protocol over TLS | 控制面必需（真相源） | 控制面只读/不可用；Gateway 降级继续服务（NFR-AVL-002） |
| 对象存储 | 出站（Agent 侧） | S3 API | 快照/归档必需 | 快照与归档失败并重试；启停不受影响（除 ARCHIVED 恢复） |
| 容器镜像仓库 | 集群侧 | OCI Distribution | 启动必需 | `ImagePullFailed` |
| 可观测/审计系统 | 出站 | Prometheus 拉取、OTLP、Webhook/Syslog/Kafka（审计 Sink）；节点日志代理采集本地审计文件 | 非必需 | 本地缓冲（本地审计文件 + outbox），恢复后补发（审计 at-least-once，ADR-0014） |
| KMS | 出站 | 云 KMS API / Vault Transit / 本地密钥文件 | 启动必需（解封数据密钥） | 控制面启动失败（fail-closed）；运行中缓存密钥 |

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
      SUP[Supervisor]
      WSC[用户代码 / IDE]
    end
  end
  U -->|TLS + 会话/PAT| API
  U -->|TLS + 工作空间 cookie / SSH key| GWY
  GWY -->|实例地址 + 实例 token| SUP
  AGENT -->|mTLS/agent token（按 Shard 签发）出站| CTRL
  SUP -->|Register 后的本地 gRPC 流，对端经 Provider 校验，仅限本实例| AGENT
  WSC -. 不可直接访问 .-> API
  WSC -. 默认拒绝 .-> TB1
```

| 边界 | 规则 |
|---|---|
| TB0 → TB1 | 所有请求必须认证（除登录页与健康检查外）；工作空间流量没有任何匿名例外（C-016，ADR-0012）；限流；审计 |
| TB1 → TB2 | 控制面**从不**主动连接集群；所有命令通过 Agent 建立的流下发（INV-RT-006）；Agent 凭据按 Shard 签发，只能上报和接收本 Shard 的数据，命令带 epoch（INV-IAM-006、INV-RT-009）。Gateway 属平台信任域，但可按 Shard 部署在运行时 Cluster 内（ADR-0011）：此时其命名空间与工作空间网络隔离，工作空间不能访问 Gateway 的管理与隧道端口，Gateway 凭据仅限本 Shard（INV-IAM-006） |
| TB2 → TB3 | Agent 对本 Shard 的工作空间拥有创建/销毁权，不读取其文件内容（快照由 Supervisor/辅助实例执行，Agent 只编排）；工作空间 Pod 中不预置任何凭据，机密只经 Agent → Supervisor 内存通道下发（NFR-SEC-010）；Agent 的 namespaced 权限限于本 Shard namespace（NFR-SEC-011） |
| TB3 ↔ TB3（同一 Shard namespace 内，0.3.4） | 同一 Shard 的各 Team 共用一个 namespace（用户裁决 OQ-043 弱隔离）：隔离依赖按 Team 标签的 NetworkPolicy（工作空间之间互访一律拒绝）与 Provider 层引用校验（INV-RT-011）；前提是该 namespace 由平台独占——除 Agent 外无人可 create pods、get/list secrets、exec，安装时自检（NFR-ISO-003） |
| TB3 → 任何 | 工作空间内代码视为**不可信**：只能通过 Supervisor 以实例 token 访问受限 API（心跳、端口上报、通知）；网络默认拒绝访问控制面与其他工作空间（NFR-SEC-004） |
| TB3 → 互联网 | 默认允许出站（可按 Team 限制，NFR-SEC-004） |

## 4. 部署拓扑变体

| 变体 | 说明 | 适用 |
|---|---|---|
| **单集群合一** | 控制面、Gateway、Agent 与工作空间在同一 K8s 集群；一个 `default` Shard，Gateway `direct` 模式 | MVP 默认、小团队 |
| **控制面独立 + 多运行时集群** | 控制面在管理集群或 VM；N 个运行时集群；每个 Cluster 划分 ≥ 1 个 Shard，每个 Shard 是一个 namespace，内有一组 Agent（活跃 + 可关闭的备用）与一个 Gateway（通常部署在该 Cluster 内，`direct`；或经 `tunnel`），每个 Shard 有自己的工作空间域与 DNS（ADR-0011/0018；多 Shard 为 P2，OQ-045） | 企业多区域、跨可用区/网段的大集群；对象过多导致单个 Agent 事件处理变慢的超大集群（OQ-042） |
| **单机 Docker** | `idekube-platform all-in-one` + Docker Provider（P1；子命令归属见 ADR-0019） | 开发、演示 |
| **气隙** | 同上任意变体，但镜像仓库、对象存储、IdP 全部内网 | 合规环境 |

## 5. 关联

- 容器级分解见 [architecture.md](architecture.md)。
- 关键流程见 [data-flow.md](data-flow.md)。
- 关键决策：ADR-0001（Agent 出站模式）、ADR-0005（Gateway 接入）、ADR-0011（Gateway 分 Shard）、ADR-0018（Shard 统一分区：namespace + 主备 Agent + Gateway）、ADR-0012（无匿名访问）、ADR-0014（审计分层）。
