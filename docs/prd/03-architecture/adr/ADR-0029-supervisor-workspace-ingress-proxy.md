# ADR-0029：Supervisor 作为工作空间入口代理——Gateway 只连接 Supervisor，主容器服务不对网络暴露

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed（0.6.0 新增）。落实所有者 2026-10-21 裁决 7（"一般使用时不存在通过 Pod IP 访问的可能；考虑到有 supervisor sidecar，可以将鉴权放在这里（supervisor 转发流量）"）。**取代** [ADR-0024](ADR-0024-supervisor-sidecar-and-workspace-secrets.md) 驱动因素 1 后半句"Supervisor 故障不使 IDE 不可用"、决策 2 表"IDE 流量与上游认证"行、决策 6 表"sidecar 运行中崩溃"行、决策 8（文件端点的入口方式）；[ADR-0023](ADR-0023-idekube-container-image-contract.md) 决策 4 中"平台入口端口取自模板 `services[]`"；[ADR-0026](ADR-0026-gateway-envoy-and-authn-plugin.md) 决策 2 第 4 步与决策 5 的转发目标、决策 7 的"注入"行、决策 9 的会话守卫实现与 CLI 隧道的插件中继、决策 10（OQ-033 的默认）。**0.6.1：决策 2 (b) 中 Agent 到 `22998` 的放行与决策 8（tunnel 模式）superseded by [ADR-0031](ADR-0031-remove-tunnel-mode.md)**（所有者裁决 10）。**0.6.3：决策 1 的 `X-Idekube-Upstream-Token` 认证与"上游令牌只有 Gateway 与本实例持有"、决策 5 中由 Gateway 推送撤销与 `/_idk/v1/revocations` 控制端点 superseded by [ADR-0035](ADR-0035-gateway-via-shard-agent.md)**（决策 3/4：Gateway → Supervisor 为 mTLS，撤销由 Agent leader 经 `:22999` 推送）；补充 0.6.3：sidecar 的 livenessProbe 与快照子进程（REL-098），见文末；补充 0.6.5：撤回"OOM 只杀子进程"的论断，改为快照内存预算与 OOM 后退让（REL-104），见文末；决策 1 中 Gateway 上游的信任锚 `ShardConfig.workload_ca_bundle` 自 0.6.5 起改为挂载的 ConfigMap `idk-shard-ca-bundle`（ADR-0035 补充 0.6.5） |
| 日期 | 2026-10-21 |
| 关联需求 | FR-NET-001, FR-NET-005, FR-NET-006, FR-NET-008, FR-NET-015, FR-WS-009, FR-RT-006, NFR-SEC-001, NFR-SEC-004, NFR-PERF-004, INV-WS-013, INV-WS-016, INV-RT-008, INV-IAM-003, AC-NET-005/015/016, AC-RT-031, FS-062, FS-063 |
| 相关 | [ADR-0028](ADR-0028-shard-workload-identity-mtls.md)（Supervisor 的证书）；[ADR-0026](ADR-0026-gateway-envoy-and-authn-plugin.md) 补充 0.6.0（Envoy 侧配置、隧道、最长连接时长、SSH host key）；[ADR-0012](ADR-0012-no-anonymous-workspace-access.md)（无匿名访问，不变） |
| 上游 | 所有者 2026-10-21 裁决 7；可靠性评审 REL-079/082/084、架构评审 ARCH-089/090（2026-10-20） |

## 背景

0.5.0 让 Gateway 直达主容器（`:80`、用户端口、`:2222`），Supervisor 不在流量路径上。idekube-container 的多数服务对网络可达者不做认证（code-server `0.0.0.0:3000 --auth none`、JupyterLab、noVNC、websocat `:2222`），上游访问令牌只保护 nginx `:80`，主容器的安全完全依赖 NetworkPolicy；而 NetworkPolicy 按端口放行 Gateway、CNI 可能不执行策略、节点与 hostNetwork 来源通常不受约束（REL-079）。保留端口来自模板作者的声明，漏声明即可越权（REL-079 (4)）。Gateway 按 Pod IP 转发时没有上游身份确认，IP 复用会把用户流量与令牌送到陌生 Pod（REL-084）。会话守卫依赖实验性的 Envoy 动态模块（REL-082、OQ-075）。

所有者裁决：正常使用中没有经 Pod IP 访问的需要；鉴权放在 sidecar，由 Supervisor 转发流量。

## 决策驱动因素

1. 主容器的任何服务都不对 Pod 外暴露；Pod 外唯一的入口是 Supervisor 的一个 TLS 端口，并且只接受本 Shard Gateway（tunnel 模式经本 Shard Agent）的来源。
2. Gateway 确认上游就是该实例（不以 IP 为身份）。
3. 保留端口由平台固定规则与运行时观察确定，不依赖模板作者。
4. 已建立连接的撤销不依赖实验性组件。
5. 代价（sidecar 故障即入口不可用、额外一跳的开销）明确、可测、可告警。

## 备选方案

| 方案 | 评估 |
|---|---|
| A 维持 0.5.0（Gateway 直达主容器，靠 NetworkPolicy） | REL-079/084 的缺口；所有者否决 |
| B 要求 idekube-container 全部服务只监听 loopback，Gateway 仍直达 `:80` | 需要修改镜像（契约扩展）；即使如此 `:80` 与 `:2222` 仍需对 Pod 外开放，IP 复用问题不解决 |
| C 在主容器内以 iptables 丢弃非 loopback 流量 | 需要 `NET_ADMIN`，超出 PSS `baseline`；主容器的 root 可以撤销规则 |
| **D（选定）Supervisor 在 `:22998` 提供 TLS 工作空间入口，校验 Gateway 的上游令牌后经 loopback 转发到主容器；NetworkPolicy 只放行这一个端口（与 Agent 的 `:22999`）** | 满足驱动 1~4；sidecar 成为入口的单点（驱动 5 的代价） |

## 决策

### 1. 工作空间入口（Supervisor `:22998`）

- Supervisor 在 `:22998` 以 ADR-0028 的证书提供 TLS（HTTP/1.1 与 HTTP/2，支持 WebSocket 升级与 SSE）。每个请求必须携带 Gateway 注入的：
  - `X-Idekube-Upstream-Token: <上游访问令牌>`：与 sidecar 投射的 `access-token`（Secret `idk-ws-<instanceId>`）常数时间比较，不符 → 401 并审计 `runtime.ingress.denied`；
  - `X-IDK-Target`：`ide` | `port:<n>` | `ssh` | `tunnel:<n>` | `files`；
  - `X-IDK-Session`：`{sid, sub, tid, iat, exp}`（会话守卫与最长时长，决策 5）。
  缺少其中任一头或格式不合法 → 400，不转发（失效安全：没有会话键的长连接不会被建立，因此不存在"登记失败但连接已建立、无法撤销"的情形，REL-082 (b)）；Supervisor 处理后删除这三个头，不转发给主容器。
- 转发目标（全部经 Pod 内 loopback）：

| `X-IDK-Target` | 目标 | 说明 |
|---|---|---|
| `ide` | `127.0.0.1:80`（nginx） | 注入 `X-Idekube-Container-Access-Token`（nginx 认证作为纵深防御保留，镜像契约 C8）；路径 `/ssh` 返回 404（SSH 只有一条经 `/_idk/ssh` 的审计路径，ARCH-090） |
| `port:<n>` | `127.0.0.1:<n>` | `n` 不在保留端口集合内（决策 3），否则 404；经 loopback 使只监听 `localhost` 的开发服务器（常见默认）也可访问 |
| `ssh` | `127.0.0.1:2222`（websocat → sshd，镜像契约 C9） | WebSocket 透传，Supervisor 不解析 SSH |
| `tunnel:<n>` | `127.0.0.1:<n>` | Supervisor 终结 WebSocket 并桥接到 TCP（取代 0.5.0 的插件中继）；`n` 不在保留端口集合内 |
| `files` | Supervisor 自身的文件处理器（P1） | 范围限于 `persistentDir`，规则见 ADR-0024 补充 0.6.0 §2 |

- Supervisor 不做用户身份认证与授权（Gateway 已完成，ADR-0026 决策 2）；它确认的是"请求来自本 Shard 的 Gateway"（上游令牌只有 Gateway 与本实例持有）。

### 2. 网络暴露（主容器服务只接受 sidecar 来源）

- **Pod 入站策略**（NetworkPolicy，取代 runtime spec §5.2 中按端口区分的旧策略）：工作空间 Pod 只允许 (a) 本 Shard Gateway Pod 到 TCP `22998`（direct 模式）、(b) 本 Shard Agent Pod 到 TCP `22999` 与 `22998`（后者用于 tunnel 模式代 Gateway 拨号）；其余一切入站拒绝，包括 Gateway 到主容器的任何端口。主容器的服务因此只能经 Pod 内 loopback 被 sidecar 访问。
- **生效自检**（REL-079 (2)）：Agent 在每个 Shard 周期运行探针（在 Shard namespace 中以最小 Pod 尝试连接一个测试工作空间 Pod 的 `80` 与 `3000`），能连通即判定 NetworkPolicy 未生效：Shard condition `NetworkPolicyNotEnforced`，Scheduler 不再向该 Shard 放置新工作空间，告警 `idekube_runtime_network_policy_enforced{shard_id} = 0`。
- **残余风险**：多数 CNI 不以 NetworkPolicy 约束来自节点或 hostNetwork Pod 的流量；这类来源仍可能直接连到主容器监听 `0.0.0.0` 的服务。缓解：安装文档要求 Shard 节点不运行不可信的 hostNetwork 工作负载；**契约扩展提案** C12"服务只监听 loopback"（例如镜像以环境变量 `IDEKUBE_BIND_ADDRESS=127.0.0.1` 让 nginx、code-server、JupyterLab、noVNC、websocat 只监听 `127.0.0.1`）落地后，平台在 Pod spec 中设置该变量，主容器服务即不再可从 Pod 外到达（是否作为 GA 前的必要条件待 OQ-080）。

### 3. 保留端口（不再依赖模板声明，取代 ADR-0023 决策 4 的取值方式）

用户端口（`port:<n>`、`tunnel:<n>`、端口发现）排除的**保留端口集合** = 以下三者之并：

1. 平台常量（配置注册表 `runtime.reservedPorts`，随镜像契约版本维护）：`22`、`80`、`2222`、`3000`、`5000`、`5901`、`6081`、`7681`、`8888`、`9999`、`18789` 与 Supervisor 的 `22990`~`22999`；
2. Supervisor 运行时从 `GET 127.0.0.1:80/health` 读到的 `services{port}`（镜像自报的全部服务端口）；
3. 模板版本 `services[]` 的端口（保留为展示与入口选择用途，不再是保护的唯一来源）。

发布模板版本时，契约测试比对镜像 `health.json` 与模板 `services[]`，不一致即不能发布（AC-RT-030）。

### 4. Gateway → Supervisor 的上游身份确认

- Gateway 的上游一律是 `<Pod IP>:22998`（direct）或经 Agent 隧道到 `22998`（tunnel），以 TLS 连接：信任锚为 `ShardConfig.workload_ca_bundle`（ADR-0028 决策 1）；按请求校验对端证书的 SAN DNS 等于路由中该实例的 `<instanceId>.instance.<shardId>.idekube.internal`（Envoy：`auto_sni` + `auto_san_validation`，SNI 取插件写入的头，ADR-0026 补充 0.6.0 §5 [Assumption：Envoy 的 `UpstreamHttpProtocolOptions.override_auto_sni_header` 满足按请求的 SNI 与 SAN 校验，验证方式为 AC-NET-019]）。
- 结果：Pod IP 被同节点任意 namespace 的新 Pod 复用时，对端拿不出该实例的证书，TLS 失败，用户流量与上游令牌都不会送到陌生 Pod（REL-084 (a)）；`ORIGINAL_DST` 指向任何非 Supervisor 的地址同样 TLS 失败，Gateway 不能被用作通往集群网络的开放代理（REL-084 (b)，另有 Envoy 侧限制，ADR-0026 补充 0.6.0 §5）。
- direct 模式下 Gateway → 工作空间的流量因此**默认加密**（OQ-033 由本决策解决）；Supervisor → 主容器为 Pod 内 loopback 明文。

### 5. 会话守卫移入 Supervisor（取代 ADR-0026 决策 9 的动态模块与插件中继）

- Supervisor 为每个经它的长连接（WebSocket、SSE、SSH over WebSocket、CLI 隧道）登记 `X-IDK-Session` 中的会话键与连接开始时间。
- **撤销**：Gateway 认证插件收到撤销条目后，向可能受影响的路由的 Supervisor 推送该条目（`POST /_idk/v1/revocations` 于 `:22998`，以上游令牌认证，载荷为撤销种类、引用与 `issuedBefore`，不含任何凭据）：`workspace` 种类只推送给该工作空间，`team`/`user_team` 推送给该 Team 的工作空间，`session`/`user`/`pat` 推送给本 Shard 全部路由；推送并发受 `gateway.sessionGuard.pushConcurrency` 限制。Supervisor 关闭会话键匹配且 `iat < issuedBefore` 的连接，Envoy 随上游关闭而关闭下游。目标 ≤ 60 s（INV-IAM-003）。
- **插件重启或 Gateway 副本替换后**：插件在就绪前向本 Shard 每个 Supervisor 推送一次当前全部撤销条目（48 h 保留期内，数量小），补上停机期间到达的撤销（REL-082 (a)）；多个副本重复推送是幂等的。
- **最长连接时长**：Supervisor 对每个长连接施加 `gateway.session.maxConnectionLifetime` 加随机抖动（ADR-0026 补充 0.6.0 §3：默认 24 h，抖动 `[0, +10%]`），到期关闭；Envoy 的 `max_stream_duration` 设为上限值作为第二道兜底。
- 实现不依赖 Envoy 动态模块（OQ-075 的候选不再需要；所有者已批准的动态模块 Go SDK 不引入）。ARCH-098 提出的"较短的最长时长 + 客户端透明重连"未采用：所有者裁决 9 要求连接至少能保持 24 h，以缩短生命周期换取撤销时效与该裁决冲突。会话守卫与入口代理同属 Supervisor，**随 MS-01 交付**。

### 6. sidecar 故障对 IDE 可用性的影响（取代 ADR-0024 决策 6 对应行）

| 情况 | 行为 |
|---|---|
| sidecar 运行中崩溃 | kubelet 独立重启 sidecar（崩溃循环时退避至最长 5 min，K8s 默认）；**期间该工作空间的 IDE、端口、SSH、CLI 隧道与文件入口不可用**（Gateway 返回 503 `WORKSPACE_ENTRY_UNAVAILABLE`）；经它的已建立连接断开，客户端重连；主容器进程与数据不受影响；工作空间 condition `SupervisorUnavailable`（警告级） |
| sidecar 不可用持续超过 `workspace.heartbeat.unhealthyAfter` | condition `Unreachable`，暂停不活动计时（用户无法使用时不因"无活动"被停止） |
| sidecar 不可用持续超过 `unreachableForceStopAfter` | 按策略强制停止（与主服务长时间不健康同一规则，FS-005） |
| 证书过期（本 Shard 全部 Agent 长时间不可达，ADR-0028） | 同"sidecar 不可用"；12 h 起告警（FS-065） |
| 主容器崩溃 | 不变（实例 `STOPPED`/`FAILED`） |

### 7. 性能与资源

- 额外开销：每个请求多一次 Pod 内 loopback 转发与一次 TLS 终止（Gateway → Supervisor 的 TLS 取代了 0.5.0 的明文）。目标：相对 0.5.0 直达，IDE 请求 p95 额外延迟 ≤ 5 ms、WebSocket 吞吐下降 ≤ 10% [Assumption：验证方式为 AC-NFR-PERF-004 的对比测量]。
- sidecar 默认资源：requests `50m` CPU / `64Mi`，limits `1` CPU / `256Mi` [Assumption，A-012：按 dogfood 中并发连接数校准]；资源计入工作空间 Pod，不计入用户的 WorkspaceClass（Pod 的 requests 为二者之和，Scheduler 的容量计算同步）。
- Supervisor 的代理以 Go 标准库实现（`net/http` 反向代理与 WebSocket 透传），不引入新依赖。

### 8. tunnel 模式

Gateway 的拨号请求经 Agent 隧道到达 Agent，Agent 只代为连接该实例的 `<Pod IP>:22998`（`DialRequest{instance_id}`，不再接受任意端口），Gateway 在该字节流上与 Supervisor 建立端到端 TLS 并做同样的 SAN 校验；Agent 无法读取或篡改其中的流量。

## 后果

- 正面：主容器服务不再对 Pod 外暴露（节点/hostNetwork 来源的残余风险由契约扩展 C12 消除）；保留端口不依赖模板作者；Gateway 能确认上游身份，IP 复用与开放代理问题消除；Gateway → 工作空间默认加密（OQ-033 关闭）；只监听 `localhost` 的开发服务器可直接作为用户端口；会话守卫不依赖实验性组件且在 MS-01 可用，插件重启不再丢失撤销能力；CLI 隧道不再经插件中继，插件重启不中断 direct 模式的隧道。
- 负面：sidecar 成为该工作空间入口的单点（崩溃即入口中断、已建立连接断开）；每个请求多一跳与一次 TLS；sidecar 需要更多 CPU 与内存；Supervisor 的代码面增大，其正确性直接影响可用性（AC-RT-031 增加入口与故障注入用例）。
- 需同步的工件：FR-NET-001/005/006/008/015、FR-RT-006、FR-WS-009、NFR-SEC-001/004、NFR-PERF-004、INV-WS-013/016、runtime spec §5.2/§5.3/§9/§12 与 interfaces §3、gateway spec §3/§5.1~§5.5/§5.11/§5.14/§9 与 interfaces、data-flow §3、system-context 信任边界、AC-NET-005/015/016/019（新增）、AC-RT-031、AC-NFR-PERF-004、FS-062/063、T-RT-06、T-NET-*、README OQ-033/075/080 与 §7"平台入口端口""上游访问令牌""会话守卫"。

## 补充（0.6.1）：tunnel 模式删除（ADR-0031）

- 驱动因素 1 中"（tunnel 模式经本 Shard Agent）"删除：Supervisor 入口只接受本 Shard Gateway 的来源。
- 决策 2 的 Pod 入站策略改为：工作空间 Pod 只允许 (a) 本 Shard Gateway Pod 到 TCP `22998`、(b) 本 Shard Agent Pod 到 TCP `22999`；其余一切入站拒绝。
- 决策 4：Gateway 的上游一律是 `<Pod IP>:22998`。
- 决策 8 删除：不存在经 Agent 隧道的拨号。
- 后果中"插件重启不中断 direct 模式的隧道"改为"插件重启不中断任何 CLI 隧道"。

## 补充（0.6.3）：sidecar 自愈与快照的资源隔离（REL-098）

- **livenessProbe**：sidecar 增加只检查本地入口与代理循环的 `livenessProbe`（`httpGet` 到 sidecar 专用端口 `22997` 的 `/livez`，该处理器确认代理循环与会话守卫的心跳在 5 s 内推进过；不依赖 Agent、证书或控制面）；`periodSeconds: 10`、`failureThreshold: 3`。Supervisor 卡死（死锁、goroutine 泄漏）时由 kubelet 重启 sidecar，行为同决策 6 的"sidecar 运行中崩溃"。原生 sidecar 支持探针（kubernetes.io Sidecar Containers 文档）。
- **RUNNING 快照在子进程中执行**：`idekube-supervisor run` 以子进程运行 `idekube-supervisor snapshot --in-place`（同一二进制），子进程设 `GOMEMLIMIT` 与 `nice 10`；分片缓冲上界 = `storage.snapshot.partSize`（默认 16 MiB）× `storage.snapshot.uploadConcurrency`（默认 2）[Assumption，A-012]。内存超限时 cgroup 的 OOM 选中占用最大的进程（子进程），快照失败并按快照重试规则处理，入口代理不受影响。
- sidecar 资源默认值不变（requests 50m/64Mi，limits 1/256Mi [Assumption]）；AC-NFR-PERF-004 增加"RUNNING 快照进行中"的入口时延测量，AC-RT-031 增加"卡死后由 livenessProbe 重启"与"快照期间无 OOMKill"。

## 补充（0.6.5）：快照子进程的内存预算与 OOM 行为（REL-104）

本补充撤回补充 0.6.3 中"内存超限时 cgroup 的 OOM 选中占用最大的进程（子进程），快照失败……入口代理不受影响"一句：在 cgroup v2 节点上，kubelet 可能为容器设置 `memory.oom.group`，容器内任一进程触发 OOM 时整个 sidecar 容器（含入口代理与会话守卫）一起被杀 [Assumption：按 Kubernetes 1.28 起的 kubelet 行为，未在本轮核实；验证方式为 AC-RT-031 (11) 在 cgroup v2 节点上实测]。因此不依赖"OOM 只杀子进程"，改为以预算保证不触发 OOM：

1. **子进程内存预算**（可计算）：分片缓冲 `storage.snapshot.partSize × uploadConcurrency`（默认 16 MiB × 2 = 32 MiB）+ zstd 压缩上下文（`zstdLevel` 3 的窗口与工作表，≤ 8 MiB [Assumption]）+ tar 读缓冲与 Go 运行时固定开销（≤ 32 MiB [Assumption]）≈ 72 MiB；子进程 `GOMEMLIMIT` = 预算 × 1.3（默认 96 MiB）。入口代理进程的稳态内存（50 个活跃 WebSocket）≤ 96 MiB [Assumption]；二者之和与 sidecar limit（256Mi）之间留出 ≥ 25% 余量。Supervisor 启动时按配置计算预算，超出 limit 的 75% 时拒绝 RUNNING 快照并报告配置错误（快照 `FAILED`，原因 `SNAPSHOT_MEMORY_BUDGET_EXCEEDED`），不在运行中冒险。
2. **OOM 后的退让**：RUNNING 快照进行中 sidecar 因 `OOMKilled` 重启时，该快照按快照重试规则失败；同一工作空间连续 `storage.snapshot.runningOomFailureLimit`（默认 2 [Assumption，A-012]）次因此失败后，不再对它执行 RUNNING 快照，控制台与快照结果提示改用 STOPPED 快照（停止后快照），直到 sidecar limit 或配置变更；避免"重试即断连"的循环。
3. **观测**：指标 `idekube_runtime_snapshot_subprocess_memory_peak_bytes{shard_id}`（直方图）与 `idekube_runtime_sidecar_oomkill_total{shard_id}`；单个工作空间的 OOM 记入快照结果与审计 `runtime.snapshot.running_oom`。
4. 同步：AC-RT-031 (11)（在 cgroup v2、Kubernetes ≥ 1.28 的节点上执行并记录内存峰值）；storage spec 配置。
