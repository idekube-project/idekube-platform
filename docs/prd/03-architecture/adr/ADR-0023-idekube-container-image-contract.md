# ADR-0023：工作空间镜像只适配 idekube-container——镜像契约 `idekube-container/v1`

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed（0.5.0 新增）。"只适配 idekube-container"为所有者已确认的决定（issue #1）。取代 A-007（"Supervisor 以静态二进制注入任意用户镜像"）与 FR-RT-006 的注入方式；与 [ADR-0024](ADR-0024-supervisor-sidecar-and-workspace-secrets.md) 共同取代 runtime spec §5.3 的 Supervisor 启动模型。特权镜像变体的支持方式待 OQ-070，user namespace 是否强制待 OQ-071。**0.6.0 补充**：决策 4 的保留端口取值方式 superseded by [ADR-0029](ADR-0029-supervisor-workspace-ingress-proxy.md) 决策 3；新增契约扩展提案 C12（服务只监听 loopback，OQ-080）、派生镜像的支持条件（OQ-078）、`IDEKUBE_INIT_HOME` 的一次性使用与 sshd host key 的安装，见文末。**0.6.3**：补充 0.6.0 §3（派生镜像的支持条件）按 OQ-078 的裁决（"不考虑这个问题"）改读为：发布闸门不变（契约一致性测试、不可变标签 + digest、白名单仓库、`workspacetemplate.manage`），通过闸门的派生镜像可以发布，但**不在支持承诺内**（控制台不另作标注，不另设机制）；C8 的 `IDEKUBE_ACCESS_TOKEN` 改由 Agent 生成（ADR-0035 决策 3） |
| 日期 | 2026-10-20 |
| 关联需求 | FR-RT-002, FR-RT-005, FR-RT-006, FR-WS-002, FR-WS-011, FR-WS-015, FR-WS-025, NFR-SEC-004, NFR-PORT-003, NFR-PORT-004, C-003, A-006, A-007, A-015, INV-WS-016, AC-RT-030 |
| 相关 | [ADR-0024](ADR-0024-supervisor-sidecar-and-workspace-secrets.md)（Supervisor sidecar 与主容器的职责交接）；[ADR-0025](ADR-0025-template-and-workspace-class-composition.md)（模板声明镜像与服务入口）；[ADR-0026](ADR-0026-gateway-envoy-and-authn-plugin.md)（Gateway 到主容器的入口与上游认证） |
| 上游 | 所有者 issue #1（2026-10-16）："工作空间环境只适配 idekube-container。请据此修订镜像支持范围和运行契约" |

## 背景

0.4.0 基线假设平台可运行**任意**用户镜像：Supervisor 以 init container 拷入共享 `emptyDir` 并作为 PID 1 替换镜像入口，负责克隆、IDE 启动、SSH 服务与心跳（A-007，AC-RT-006 以 `ubuntu:24.04` 验证）。所有者裁决工作空间只适配 [idekube-container](https://github.com/idekube-project/idekube-container)。该项目的镜像有自己的完整启动流程，平台必须以它为准，而不是替换它。

**已核实的 idekube-container 事实**（`Confirmed`：来自该仓库 `main` 分支的 `artifacts/rootfs/startup.sh`、`install-scripts/setup-user.sh`、`etc/supervisor/conf.d/*.conf`、各镜像仓库的 `Dockerfile`、`etc/idekube/health.json`、`etc/nginx/sites-enabled/default` 与 `tests/`，核实日期 2026-10-17）：

| 方面 | 事实 |
|---|---|
| 镜像族与变体 | `featured`（`base`、`speit`、`speit-ai`、`dind`、`kathara`、`ros2`：noVNC 桌面 + code-server + SSH）、`coder`（`base`、`conda`：code-server + SSH）、`jupyter`（`base`、`speit-ai`：JupyterLab + SSH）、`agent`（`base`、`openclaw`、`hermes`：ttyd 终端 + Claude Code/opencode 等 + SSH）；无 JetBrains 镜像 |
| 系列与架构 | universal 系列基于 `ubuntu:24.04`，`linux/amd64`+`linux/arm64`；ascend 系列基于 `ascendai/cann`，仅 `linux/arm64`（`featured-base`、`featured-speit-ai`、`jupyter-base`、`jupyter-speit-ai`） |
| 仓库与标签 | `ghcr.io/idekube-project/idekube-container-<flavor>[-base]`；base 仓库标签 `<VERSION>[-ascend][-staging]`，应用仓库 `<variant>-<VERSION>[-ascend][-staging]`；正式版本取自 git tag（如 `v1.0.0`），另有 `stable` 别名 |
| 入口 | `ENTRYPOINT ["/startup.sh"]`，镜像未声明 `USER`，以 root 运行 |
| 启动流程 | `startup.sh`：(1) 若设 `I_AM_INIT_CONTAINER` 则执行 init 脚本退出；(2) 若 `/rootfs` 为挂载点则 bind 挂载 `/dev`/`/proc`/`/sys` 等并 `chroot`（持久根文件系统模式）；(3) `IDEKUBE_USER_UID` 非空时 `usermod -u` 并 `chown -R` home；(4) `IDEKUBE_PREFERED_SHELL`；(5) home 属主不符时 `chown -R`；(6) home 为空（忽略 `lost+found`）或设 `IDEKUBE_INIT_HOME` 时从 `/etc/skel` `rsync`；(7) 无 `~/.ssh` 时生成密钥；`IDEKUBE_AUTHORIZED_KEYS`（base64）写入 `authorized_keys`（每次启动覆盖）；(8) `authn.sh` 按 `IDEKUBE_ACCESS_TOKEN` 配置 nginx；(9) 按名称顺序执行 `/etc/idekube/startup.bash/*.sh`（可执行文件，失败只告警）；(10) `exec tini -- supervisord -n` |
| 运行用户 | `idekube`，UID/GID 1000，home `/home/idekube`，免密 sudo（`NOPASSWD: ALL`），账户口令为 `idekube`；sshd `PasswordAuthentication no` |
| 进程与端口 | supervisord（root）托管：nginx `:80`（全部服务的路径反代与 `/` 落地页）、sshd `:22`、websocat `ws-l:0.0.0.0:2222 → 127.0.0.1:22`、`idekube-healthcheck` `127.0.0.1:9999`；以 `idekube` 运行的服务：code-server `0.0.0.0:3000`（`--auth none`）、JupyterLab `8888`、TurboVNC `:5901` + noVNC `6081`、ttyd `127.0.0.1:7681`、dufs `127.0.0.1:5000`（`/files`）、openclaw `18789`、dind 变体的 dockerd |
| 路径 | nginx：`/`（落地页）、`/coder/`、`/jupyter/`、`/vnc/`、`/terminal`、`/agent`、`/ssh`（WebSocket SSH）、`/health`（无认证 JSON） |
| 就绪 | `/health` 返回 `{status, branch, entry, services{<name>{port, path, healthy}}}`；`/etc/idekube/health.json` 声明每个变体的 `entry`、`main` 与服务表；项目测试在启动后等待 20 s，再以 120 s 为上限轮询 |
| 认证 | `IDEKUBE_ACCESS_TOKEN` 非空时，nginx 对除 `/ssh` 与 `/health` 外的全部路径要求同值的 query 参数、cookie `idekube_container_access_token` 或请求头 `X-Idekube-Container-Access-Token`；`/ssh` 只靠 SSH 公钥认证 |
| 特权 | `featured/dind`、`featured/kathara` 需要 `privileged`；Chromium 沙箱与 FUSE 在非特权下不可用；持久根文件系统模式需要 mount（`CAP_SYS_ADMIN`） |
| 加速器 | NVIDIA（`NVIDIA_VISIBLE_DEVICES=all`、VirtualGL）与 Huawei Ascend（ascend 系列） |

## 决策驱动因素

1. 以 idekube-container 现有启动流程为准，不替换其入口（所有者裁决 + issue #1"主容器已有启动流程"）。
2. 平台只依赖镜像中**已有**的行为；需要镜像改动的能力列为契约扩展提案，不作为当前前提。
3. 默认运行时安全基线可落在 Kubernetes Pod Security Standards 的某一级上，并可自检。
4. 每个受支持的镜像变体都能以一致性测试验证（AC-RT-030）。

## 备选方案

| 方案 | 评估 |
|---|---|
| A 保留 0.4.0：Supervisor 作为 PID 1 替换入口 | 跳过 `startup.sh` 会失去 home 初始化、nginx、sshd、supervisord 托管的全部服务；与"已有启动流程"矛盾 |
| B 平台改造镜像（派生镜像或修改 idekube-container 仓库） | 超出"适配"范围；每个变体都要维护派生镜像 |
| **C（选定）保留镜像入口，定义平台依赖的契约 `idekube-container/v1`；平台的附加行为只经契约中的扩展点（环境变量、`/etc/idekube/startup.bash/` 钩子、共享卷）注入；Supervisor 以 sidecar 运行（ADR-0024）** | 最小耦合；契约可测试；镜像自身的演进以契约版本隔离 |

## 决策

### 1. 支持范围

- 工作空间主容器只运行 idekube-container 镜像，经模板（ADR-0025）选择；`.idekube.yaml` 的 `image` 字段不再支持任意镜像（FR-WS-011，产生 `ConfigWarning` 并忽略）。
- **受支持（验收范围）**：universal 系列的 `featured/{base, speit, speit-ai, ros2}`、`coder/{base, conda}`、`jupyter/{base, speit-ai}`、`agent/{base, openclaw, hermes}`。ascend 系列在 WorkspaceClass 提供 arm64 与 Ascend NPU 时受支持（P2 [Assumption：验证方式为在 Ascend 节点上通过 AC-RT-030]）。
- **当前不支持**：`featured/dind`、`featured/kathara`（需要 `privileged`）、持久根文件系统模式（`/rootfs` 挂载与 `I_AM_INIT_CONTAINER`）、依赖 Chromium 沙箱或 FUSE 的用法（OQ-070，默认不支持）。
- 模板只能引用固定版本标签（`<variant>-vX.Y.Z` 或 base 仓库的 `vX.Y.Z`），不得引用 `stable`、`latest`、`edge` 或带 `-staging` 的标签；发布模板版本时解析并记录镜像 digest，实例按 digest 拉取（ADR-0025）。

### 2. 契约 `idekube-container/v1`（平台依赖的镜像行为）

| 契约项 | 要求（平台依赖的行为） | 平台的使用方式 |
|---|---|---|
| C1 入口 | 镜像入口为 `/startup.sh`，以 root 启动 | 平台不设置 `command`/`args` |
| C2 运行用户 | 存在用户 `idekube`（默认 UID 1000），`IDEKUBE_USER_UID` 可覆盖 UID | 模板参数 `userUID`（默认 1000）同时用于主容器的 `IDEKUBE_USER_UID` 与 Supervisor sidecar 的 `runAsUser` |
| C3 持久目录 | home `/home/idekube` 是用户的工作目录根；home 为空时从 `/etc/skel` 初始化，非空时不覆盖 | 平台把工作空间的持久卷挂载到 `/home/idekube`（`persistentDir`）；仓库克隆到 `/home/idekube/workspace`（`workingDir`，模板可覆盖） |
| C4 启动钩子 | 在 home 初始化与 SSH 公钥导入之后、supervisord 之前，以 root 依名称顺序执行 `/etc/idekube/startup.bash/*.sh` | 平台以 ConfigMap 子路径挂载一个钩子 `90-idekube-platform.sh`（ADR-0024 决策 4） |
| C5 进程托管 | 入口最终 `exec tini -- supervisord`；SIGTERM 经 tini 转发给 supervisord，其停止全部服务 | `terminationGracePeriodSeconds` 取 FR-WS-002 的优雅期 |
| C6 HTTP 入口 | nginx 监听 `:80`，以路径反代镜像内的服务，`/` 为落地页 | Gateway 的 IDE 入口（无端口子域）转发到主容器 `:80` |
| C7 健康 | `GET :80/health`（无认证）返回 JSON：`entry`、`services{<name>{port, path, healthy}}`；`/etc/idekube/health.json` 声明 `main` | Supervisor 以 `main` 服务的 `healthy` 判定入口就绪（`ideReady`）；K8s 的探针只做 TCP `:80` 存活检测 [Assumption：`/health` 在服务不健康时的 HTTP 状态码未核实，验证方式为 AC-RT-030 (3)] |
| C8 上游认证 | `IDEKUBE_ACCESS_TOKEN` 非空时，nginx 对 `/ssh`、`/health` 以外的路径要求请求头 `X-Idekube-Container-Access-Token` 等于该值 | 平台为每个实例生成上游访问令牌（32 字节随机值的 base64url，不含 `=`，满足镜像 `authn.sh` 对字符集 `[A-Za-z0-9._:@%+-]` 的校验），经 Secret 以该环境变量提供；Gateway 在转发到 `:80` 时注入该请求头（ADR-0024 决策 5、ADR-0026） |
| C9 SSH | sshd `:22` 只接受公钥；websocat 在 `:2222` 把 WebSocket 桥接到 sshd；`IDEKUBE_AUTHORIZED_KEYS`（base64）在每次启动时写入 `authorized_keys` | Gateway 把 SSH over WebSocket 转发到 `:2222`（ADR-0026）；平台以该变量提供 owner 的公钥，运行中的变更由 Supervisor 更新 `authorized_keys` |
| C10 shell | `IDEKUBE_PREFERED_SHELL` 指定登录 shell | 模板参数 `shell` |
| C11 服务表 | 镜像的服务端口与路径以 `health.json` 为准（见背景表） | 模板逐项声明服务（`services[]`），这些端口是**平台入口端口**，不能作为用户端口暴露（决策 4） |

契约之外的镜像行为（如落地页内容、具体工具版本）不是平台依赖。契约的变化（idekube-container 的不兼容改动）以新的契约版本 `idekube-container/v2` 与新的 ADR 处理；模板版本声明自己所依赖的契约版本（ADR-0025）。[Assumption A-015：idekube-container 后续发布在同一主版本内保持 v1 契约；验证方式为每次模板发布前对该镜像运行 AC-RT-030 的一致性测试]

### 3. 容器权限与资源要求

**主容器的安全上下文（安全档位 `baseline`，默认）**：镜像入口需要 root（`usermod`、`chown`、sshd 特权分离、`sudo`），因此不能运行在 PSS `restricted` 下。平台为主容器设置：

- `runAsUser: 0`（容器内 root），`allowPrivilegeEscalation: true`（`sudo`），`privileged: false`；
- `capabilities: drop [ALL], add [CHOWN, DAC_OVERRIDE, FOWNER, FSETID, KILL, SETGID, SETUID, SETPCAP, NET_BIND_SERVICE, SYS_CHROOT, AUDIT_WRITE]`——均在 PSS `baseline` 允许的集合内（不含 `NET_RAW`、`MKNOD`、`SYS_ADMIN`）；
- `seccompProfile: RuntimeDefault`；不挂载 hostPath，不使用 hostNetwork/hostPID/hostIPC；
- Shard namespace 的 PSS 标签为 `baseline`（enforce），安装自检核对；
- **user namespace**：K8s 支持时设 `hostUsers: false`，使容器内 root 映射为节点上的非特权用户（配置 `providerConfig.kubernetes.userNamespaces: auto | required | disabled`，默认 `auto` [Assumption]，是否强制待 OQ-071）。

Supervisor sidecar 与快照辅助实例仍满足 PSS `restricted`（ADR-0024）。

**残余风险（记录，需所有者知悉）**：工作空间用户在容器内拥有 root（免密 sudo），容器逃逸面大于 `restricted`；缓解为 `baseline` 能力集、`RuntimeDefault` seccomp、不挂载 hostPath、可用时启用 user namespace、工作空间之间网络默认拒绝（C-010），以及"每个工作空间的 root 只作用于用户自己的环境"。镜像的默认账户口令 `idekube` 只影响 `su`/本地登录（SSH 不接受口令），平台不依赖它。

**资源要求**（模板的最低要求，供 WorkspaceClass 组合校验，ADR-0025；数值为 [Assumption]，经 AC-RT-030 与 dogfood 校准）：

| 镜像族 | 最低 CPU / 内存 | 其他 |
|---|---|---|
| `featured`（桌面、VNC、VirtualGL） | 2 核 / 4 GiB | `/dev/shm` 以 `emptyDir{medium: Memory, sizeLimit}` 提供（默认 1 GiB，桌面浏览器所需；对应 compose 示例中的 `ipc: host`）；`speit-ai` 需要 NVIDIA GPU 才能使用加速功能 |
| `coder` | 1 核 / 2 GiB | — |
| `jupyter` | 1 核 / 2 GiB | `speit-ai` 同上；ascend 系列需要 Ascend NPU 与 arm64 |
| `agent` | 1 核 / 2 GiB | — |
| JetBrains 远程开发（任一族，经 SSH） | 2 核 / 4 GiB | 后端安装在 home 中（持久） |

镜像体积为数 GB 级，冷启动时间受节点上的镜像缓存影响（NFR-PERF-001 的前提是"镜像已在节点缓存"）。

### 4. 平台入口端口与用户端口

模板声明的服务端口（如 `3000`、`8888`、`6081`、`5901`、`7681`、`5000`、`18789`）、`80`、`22`、`2222`、`9999` 与 Supervisor 的端口（`22999`、`22998`）是**平台入口端口**：只经 IDE 入口（主容器 `:80` 的 nginx，带上游认证）或平台定义的入口访问，**不能**作为用户端口暴露，也不会被端口发现报告为可暴露端口（INV-WS-016）。原因：例如 code-server 以 `--auth none` 监听 `0.0.0.0:3000`，若 `3000-<wsId>` 被当作 `team` 端口转发，同 Team 成员将绕过 IDE 入口获得 owner 的终端。

### 5. 初始化、启动、停止与重启时主容器与 Supervisor 的交接

（详细协议见 ADR-0024 与 runtime spec §5.3）

| 阶段 | 主容器（镜像自身） | Supervisor sidecar（平台） |
|---|---|---|
| Pod 启动 | 等待 sidecar 就绪后启动（K8s 原生 sidecar 顺序） | 先启动：建立 Agent 可连接的 TLS 服务端，就绪后主容器才启动 |
| 初始化 | `startup.sh`：UID、shell、home 初始化、SSH 公钥、nginx 认证；执行平台钩子（写"home 已初始化"标记、配置 git 凭据助手与环境变量文件、启动任务执行器）；启动 supervisord 与全部服务 | 等待"home 已初始化"标记后执行内容初始化（首次：克隆到临时目录再原子改名为 `workingDir`）；读取 `.idekube.yaml` 上报；投递任务脚本；轮询 `/health` 判定入口就绪 |
| 运行 | IDE 与服务由 supervisord 托管；流量经 Gateway 直达主容器 | 端口发现、状态、RUNNING 快照、带外文件操作、`authorized_keys` 维护 |
| 停止 | SIGTERM → tini → supervisord 停止服务，优雅期内退出 | 主容器退出后收到 SIGTERM（原生 sidecar 顺序），执行 `sync` 后退出 |
| 重启（下一次启动） | home 非空，不再从 `/etc/skel` 初始化；`authorized_keys` 被 `IDEKUBE_AUTHORIZED_KEYS` 覆盖为当前值 | `contentInitializedAt` 已写入，不再克隆（REL-073） |

### 6. JetBrains 场景

- idekube-container 不提供 JetBrains 镜像；JetBrains 以**远程开发（JetBrains Gateway 客户端 + 在工作空间中运行的 IDE 后端）**经 SSH 适配：客户端以 `idekube ws ssh-config` 生成的 `ProxyCommand`（SSH over WebSocket，ADR-0026）连接，后端由客户端下载到 `~/.cache/JetBrains/RemoteDev/`（位于持久 home，下次启动无需重新下载）。
- 适配要求：任一受支持的镜像族均可（都提供 sshd）；WorkspaceClass 满足决策 3 的 JetBrains 最低资源；后端下载需要出站访问 JetBrains 的分发地址，气隙部署由管理员预置后端或配置内部镜像 [Assumption：验证方式为 MS-02 气隙演练]。
- 版本兼容：后端版本由客户端选择，平台不固定；验收范围为一个当前 IntelliJ IDEA 版本经 JetBrains Gateway 连接 `coder/base` 并完成打开项目、编辑、运行终端（AC-WS-015 (3)）。JetBrains 的优先级仍为 P1（OQ-004）。

## 后果

- 正面：不再替换镜像入口；平台依赖的镜像行为有清单且可测试；IDE、SSH 与服务由镜像自带，平台不再交付 IDE 启动器。
- 负面：主容器以 root 入口运行，安全基线由 `restricted` 降为 `baseline`（缓解见决策 3）；不再支持任意镜像（`ubuntu:24.04` 裸镜像等），第二个 Provider（Docker）同样只运行这些镜像；特权变体当前不可用（OQ-070）；K8s 最低版本提高到原生 sidecar 可用的版本（A-016）。
- 契约扩展提案（不是当前前提，需要 idekube-container 配合时再立 ADR）：落地页显示平台通知、`/health` 以 HTTP 状态码表达就绪、sshd 信任平台 SSH 用户 CA（OQ-076）。
- 需同步的工件：C-003（安全基线）、A-006、A-007（改写为已被取代）、A-015/016（新增）、FR-RT-002/005/006、FR-WS-002/011/015、NFR-SEC-004、NFR-PORT-004、runtime spec §5.2/§5.3/§5.7（新增）与 §12、workspace spec §5.4、INV-WS-016（新增）、AC-RT-002/006 改写、AC-RT-030（新增）、AC-WS-015 改写、FS-064（新增）、T-RT-05/06、T-QA-05（新增）。

## 补充（0.6.0）：保留端口、loopback 契约扩展、派生镜像与 home 重新初始化

1. **保留端口**（取代决策 4 中"模板 `services[]` 的端口即平台入口端口"的取值方式，ADR-0029 决策 3）：保留端口集合 = 平台常量（配置注册表 `runtime.reservedPorts`，随契约版本维护）∪ Supervisor 运行时从 `/health` 读到的服务端口 ∪ 模板 `services[]` 的端口；发布模板版本时契约测试比对 `health.json` 与 `services[]`，不一致即不能发布（REL-079 (4)）。决策 4 的理由（code-server `--auth none`）保持。
2. **契约扩展提案 C12：服务只监听 loopback**（所有者 2026-10-21 裁决 7 的后果）：例如镜像支持 `IDEKUBE_BIND_ADDRESS=127.0.0.1`，使 nginx、code-server、JupyterLab、noVNC、TurboVNC、websocat 只监听 `127.0.0.1`。在它落地之前，主容器服务仍监听 `0.0.0.0`，Pod 外的唯一屏障是 NetworkPolicy（只放行 Supervisor 端口，ADR-0029 决策 2）与生效自检；节点与 hostNetwork 来源的残余风险见 ADR-0029。是否把 C12 作为 GA 前的必要条件待 OQ-080。
3. **派生镜像**（PR-066 (a)）：企业在官方 idekube-container 镜像之上派生（加入内部 CA、代理、内部工具）的镜像是否属于"只适配 idekube-container"待 OQ-078。默认 [Assumption，OQ-078]：受支持，条件为 (i) 以官方镜像为基础，(ii) 以不可变标签加 digest 引用（决策 1 的"固定版本标签"规则对派生镜像改为"任意不可变标签 + 发布时记录的 digest"），(iii) 该 digest 通过契约一致性测试（AC-RT-030），(iv) 仓库在平台镜像白名单内（FR-ADM-003）；模板仍只能由持有 `template.manage` 者发布。
4. **`IDEKUBE_INIT_HOME` 的一次性使用**（PR-059 (b)）：工作空间换用另一个模板后，持久 home 已由前一个镜像的 `/etc/skel` 初始化，新镜像不会再初始化它（C3）。工作空间设置增加一次性选项"下次启动按新模板重新初始化 home 配置"（P1），为该次启动设置 `IDEKUBE_INIT_HOME=1`，之后自动清除 [Assumption：镜像以 `rsync` 从 `/etc/skel` 复制、不删除 home 中已有的其他文件、同名文件被覆盖；验证方式为 AC-RT-030 (16)]。控制台在切换模板时提示这一点。
5. **SSH host key 的安装**（ADR-0026 补充 0.6.0 §6）：Supervisor（原生 sidecar，先于主容器启动）把该工作空间的 host key 写入 `idk-run`，平台钩子（C4 时点，root，早于 supervisord 启动 sshd）把它安装为 `/etc/ssh/idekube_host_key`（root，0600）并写入 `/etc/ssh/sshd_config.d/90-idekube.conf` 的 `HostKey` [Assumption：镜像的 `sshd_config` 包含 `sshd_config.d/*.conf`（Ubuntu 24.04 的默认），验证方式为 AC-RT-030 (17)]。
6. **开发者可见的限制**（PR-066 (3)）：控制台的模板说明与发布说明必须写明：工作空间内不能运行 Docker（`dind` 不受支持，OQ-070）；只有 home（`persistentDir`）在停止后保留，其他位置（含 `sudo apt-get install` 的结果）在停止后丢失；`init` 任务只执行一次（ADR-0025 补充 0.6.0 §6）。
