# ADR-0025：模板（暂定名）与 WorkspaceClass 的自由组合

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed（0.5.0 新增）。"模板描述环境内容与启动配置、WorkspaceClass 描述资源规格、二者可自由组合"为所有者已确认的决定（issue #3）。"模板"的正式术语名称待 OQ-068（本文与各文档暂用"模板（Template）"，标识符暂用 `Template`/`TemplateVersion`，在 OQ-068 裁决前不写入 proto 与 UI 字符串）；已有工作空间的版本默认策略待 OQ-069；Team 级模板待 OQ-077。**0.6.0 补充**（所有者 2026-10-21 裁决 8）：版本号改为单调递增的语义化版本，引用方式参考 GitHub Actions（按主版本或次版本浮动、按精确版本固定），撤回要求先有更高的修复版本，工作空间不降级；创建与首次启动可选择任意允许的模板；启动因模板被拒时开发者有自助出口（设置修改提前到 MS-01）。决策 1 的 `version`（整数）与 `templateVersionPolicy`、决策 5 的撤回与版本策略规则 superseded by 补充 0.6.0，见文末。**0.6.3 补充**（ADR-0034 决策 4/5 的完整规则，ARCH-102、PR-073）：补充 0.6.0 §2 中"只写 `<slug>` 时……在写入时展开为显式的主版本引用（因此主版本的提升永远不会自动发生）"与"创建时未显式选择版本的工作空间得到浮动主版本引用" superseded by 补充 0.6.3 §1（只写 slug 原样保存、每次启动跟随最新 `ACTIVE`，可跨主版本）；补充 0.6.0 §7 的事件名与全文的英文标识按补充 0.6.3 §3 的改名清单读取 |
| 日期 | 2026-10-20 |
| 关联需求 | FR-WS-001, FR-WS-007, FR-WS-011, FR-WS-015, FR-WS-024, FR-WS-025, FR-SCM-003, FR-TEN-008, FR-TEN-020, FR-ADM-002, INV-WS-011, INV-WS-015, SM-Template, AC-WS-031~033 |
| 相关 | [ADR-0023](ADR-0023-idekube-container-image-contract.md)（模板引用的镜像必须满足契约）；[ADR-0024](ADR-0024-supervisor-sidecar-and-workspace-secrets.md)（任务的执行）；[ADR-0017](ADR-0017-authorization-model-v2.md)（信任锚类权限） |
| 上游 | 所有者 issue #3（2026-10-16）："以'模板'作为当前讨论名称，模板与 WorkspaceClass 可自由组合。模板描述环境内容与启动配置，WorkspaceClass 描述资源规格" |

## 背景

0.4.0 中"环境内容与启动配置"分散在四处：`.idekube.yaml` 的 `image`/`tasks`/`ports`/`ide`、平台注册的 IDE（镜像与启动命令）、Project 覆盖、工作空间设置；WorkspaceClass 只描述资源。工作空间只适配 idekube-container 之后（ADR-0023），镜像、服务入口与运行用户都由镜像族决定，需要一个平台管理的、版本化的实体把它们固定下来，并与 WorkspaceClass 正交组合。

## 决策驱动因素

1. 正交：模板只描述"跑什么、怎么启动"，class 只描述"多大、放哪"；任意组合在写入与启动时经能力校验。
2. 可预期：已有工作空间何时、因何使用新版本，事前可见（延续 FR-WS-024 的"下次启动生效"与来源预览）。
3. 可治理：模板决定在许多用户的工作空间中运行的代码，修改权属于信任锚。
4. 配置的生效时机明确：在实例创建前即需要的字段（镜像、资源）不能依赖克隆之后才读到的 `.idekube.yaml`。

## 备选方案

| 方案 | 评估 |
|---|---|
| A 把镜像放进 WorkspaceClass | 资源与内容耦合，组合数爆炸；违背所有者裁决 |
| B 不引入新实体，扩展 IDE 注册与 `.idekube.yaml` | 镜像仍由仓库文件任意指定，与"只适配 idekube-container"冲突；没有版本与弃用 |
| **C（选定）平台目录中的模板 + 不可变的模板版本**；工作空间在每次启动时解析（模板, 版本, class）；能力校验在写入与启动时执行 | 版本可审计、可弃用；与 class 的生命周期规则同构 |

## 决策

### 1. 实体

- **Template**（暂定名）：`id`、`slug`（全局唯一）、`displayName`、`description`、`scope: PLATFORM`（Team 级模板为提案，OQ-077）、`status: ACTIVE | DEPRECATED`、`latestVersion`。
- **TemplateVersion**（不可变）：`templateId`、`version`（单调递增整数）、`status: ACTIVE | WITHDRAWN`、`publishedAt`、`publishedBy`，以及内容：

| 字段 | 含义 |
|---|---|
| `imageContract` | 依赖的镜像契约版本（当前只有 `idekube-container/v1`，ADR-0023） |
| `image` | 镜像仓库与固定版本标签；发布时解析并记录 `imageDigest`，实例按 digest 拉取 |
| `flavor`、`lineup` | 镜像族与系列（如 `coder`、`universal`），用于展示与能力校验 |
| `user` | `{name: idekube, uid: 1000}`（`uid` 可作为参数覆盖） |
| `persistentDir`、`workingDir` | 默认 `/home/idekube` 与 `/home/idekube/workspace` |
| `services[]` | `{name, kind: WEB \| TERMINAL \| DESKTOP \| SSH, port, path, entry: bool}`，与镜像的 `health.json` 一致；`entry=true` 的服务是默认入口；这些端口是平台入口端口（INV-WS-016） |
| `mainService` | 判定就绪的服务（镜像 `health.json` 的 `main`） |
| `ssh` | `{enabled, wsPort: 2222}`（ADR-0023 C9） |
| `ide[]` | 该模板支持的 IDE 入口（`vscode-web` → code-server 服务、`jupyter`、`desktop`、`terminal`、`jetbrains-gateway` → SSH），第一个为默认 |
| `tasks[]` | 模板级任务（如创建 conda 环境），与 `.idekube.yaml` 的任务合并（模板在前） |
| `env{}` | 非机密的默认环境变量 |
| `parameters[]` | 可被覆盖的参数：`{name, type, default, allowedValues?, overridableBy: [PROJECT, REPO_CONFIG, WORKSPACE]}`；内置参数 `userUID`、`shell`；未声明的参数一律不可覆盖 |
| `requirements` | `{minCpu, minMemoryGiB, minStorageGiB, arch[], accelerator: NONE \| NVIDIA \| ASCEND, accelerationOptional: bool, shmSizeGiB?, securityProfile: BASELINE}`（`PRIVILEGED` 待 OQ-070） |

- **WorkspaceClass** 增加能力字段：`arch[]`（空 = 不限制，由 class 的 `providerExtensions` 自行保证调度到匹配节点）、`accelerator: NONE | NVIDIA | ASCEND` 与 `acceleratorCount`；其余不变。
- **TeamSettings** 增加 `defaultTemplateId`、`allowedTemplateIds`（空 = 不限制，继承只能收窄，FR-TEN-019）；**Project** 覆盖增加 `templateId` 与 `templateParameters`；**工作空间自身的设置**（`settings`）增加 `templateId?`、`templateVersionPolicy?: LATEST | PINNED`、`pinnedTemplateVersion?`、`templateParameters{}`；Workspace 增加只读的 `templateId`/`templateVersion`（最近一次启动解析出的有效值）。

### 2. 与 IDE、WorkspaceConfig、Project、工作空间设置的关系

| 概念 | 0.5.0 的定位 |
|---|---|
| IDE（`ideId`） | 不再携带镜像与启动命令；它是"入口"的选择：`ideId` 必须是所选模板版本 `ide[]` 中的一项，决定控制台"打开"按钮的目标（WEB 入口的路径，或 `jetbrains-gateway` 的 SSH 配置说明）。IDE 目录保留为入口种类的注册表（FR-WS-015） |
| WorkspaceConfig（`.idekube.yaml`） | 仓库作者对环境的**偏好与补充**：`template`、`workspaceClass`、`ide` 为偏好（受 Team 允许列表约束）；`tasks`、`ports`、`env`、`parameters`（只限模板声明为 `REPO_CONFIG` 可覆盖者）为补充；`image` 不再支持（`ConfigWarning`） |
| Project | Team 对某仓库的标准化：可覆盖模板、class、IDE、参数与环境变量 |
| 工作空间设置 | 用户对自己工作空间的显式选择，优先级最高（只能在停止时修改，FR-WS-024） |

### 3. 解析顺序、参数覆盖与继承

合并顺序（后者覆盖前者，与 workspace spec §5.4 一致）：**平台默认 → Team 设置（含继承） → Project 覆盖 → `.idekube.yaml`（已缓存的偏好） → 工作空间自身的设置**。

- 模板与 class 各自独立解析；选中的模板必须在 Team 有效 `allowedTemplateIds` 内，class 必须在 `allowedWorkspaceClassIds` 内（写入时判定，INV-WS-011/015）。
- 参数：从模板版本的默认值开始，依次应用 Project、`.idekube.yaml`、工作空间设置中的覆盖；某一层的覆盖只在模板为该参数声明了该层（`overridableBy`）时生效，否则忽略并在 `ResolvedConfig.warnings` 中注明；值须满足 `type`/`allowedValues`。
- 任务：模板任务在前，`.idekube.yaml` 任务在后；Project 不定义任务（不变）。
- 环境变量：平台默认 → 模板 `env` → Team → Project → `.idekube.yaml` → 用户级 → 工作空间 `envOverrides`（受限名单规则不变，FR-WS-008）。
- 每个字段记录来源（`SETTINGS`、`REPO_CONFIG`、`PROJECT`、`TEAM_DEFAULT`、`PLATFORM_DEFAULT` 与来源 ID），`next_start_settings` 返回下次启动将使用的模板、版本、class、IDE 及其来源（FR-WS-024 (3) 的延伸）。

### 4. 两阶段配置解析与 `.idekube.yaml` 的生效时机

- **阶段 1（实例创建前，`start` 命令写入时）**：解析模板与版本（得到镜像 digest、用户、目录、服务、要求）、class、IDE、参数与环境变量；执行能力校验（决策 6）与配额预留；结果写入 WorkspaceInstance 的 `resolvedConfig`。阶段 1 使用的 `.idekube.yaml` 是**上一次内容初始化后缓存的偏好**（`workspaces.repo_config`）；首次启动时，若仓库来源的 SCM 插件支持读取单个文件（`GetFile` 能力），server 在创建时预读 `.idekube.yaml` 的偏好（P1，失败不阻止创建）；否则首次启动不使用仓库偏好。
- **阶段 2（内容初始化之后，`INITIALIZING`）**：Supervisor 读取 `.idekube.yaml`，控制面校验并解析 `tasks`、`ports`、`env`、可覆盖参数中**不影响实例定义**的部分，经 `ApplyTasks` 生效于本次运行；同时更新缓存的偏好。
- **生效规则**：`template`、`workspaceClass`、影响镜像或资源的参数、`ide` 只在**阶段 1** 生效；阶段 2 读到的值与本次运行不同时，不重启实例，加 condition `ConfigChangePending`（"仓库配置要求的模板/规格将在下次启动生效"），并反映在 `next_start_settings` 中。仓库偏好与工作空间自身设置冲突时以后者为准（不加该 condition）。

### 5. 版本、更新、弃用与已有工作空间下次启动的行为

- 发布：持有 `template.manage` 者发布新版本（内容不可变；发布时校验镜像标签为固定版本、解析 digest，并要求该镜像通过契约一致性测试的记录——测试由 CI 执行，发布时只校验记录存在 [Assumption]）；`latestVersion` 指向最新的 `ACTIVE` 版本。
- 版本策略：工作空间设置 `templateVersionPolicy` 为 `LATEST`（默认 [OQ-069]）时每次启动解析最新 `ACTIVE` 版本；`PINNED` 时使用 `pinnedTemplateVersion`。新版本发布不影响运行中的实例，只在下次启动生效；`next_start_settings` 提示"下次启动将使用版本 N（当前运行 M）"。
- 撤回（`WITHDRAWN`，用于有安全问题的版本）：`LATEST` 的工作空间下次启动自动使用其他最新 `ACTIVE` 版本；`PINNED` 到被撤回版本的工作空间启动被拒（`409 TEMPLATE_VERSION_WITHDRAWN`，详情给出可用版本），owner 修改设置后再启动；不能撤回模板的最后一个 `ACTIVE` 版本（应弃用模板）。
- 弃用（模板 `DEPRECATED`）：不能被新的引用选择（创建、Team 默认与允许列表、Project、工作空间设置）；已有工作空间照常启动并带信息级 condition `TemplateDeprecated`（与 class 的弃用规则同构，FR-ADM-002）；`DeprecateTemplate` 的响应列出受影响的 Team、Project 与工作空间数。删除要求已弃用且无任何引用（含保留期内已删除的工作空间），否则 `409 TEMPLATE_IN_USE`。
- 升级风险：持久 home 跨版本保留，镜像的工具链变化可能使 home 中的状态（如 conda 环境、编辑器扩展）不兼容；平台不自动迁移，版本说明（`releaseNotes`）在控制台展示。

### 6. 组合的能力校验规则

在创建、修改工作空间设置、修改 Team 默认/Project 覆盖（只校验本次改动的字段）以及每次启动的阶段 1 执行；启动时只做 (1)~(4)，不因模板或 class 此后被弃用或移出允许列表而拒绝已有工作空间（与 INV-WS-011 一致）：

| # | 规则 | 失败时 |
|---|---|---|
| 1 | class 的 CPU、内存、存储 ≥ 模板 `requirements` 的最低值 | `409 TEMPLATE_CLASS_INCOMPATIBLE{reason: INSUFFICIENT_RESOURCES}` |
| 2 | 模板 `arch[]` 与 class `arch[]` 有交集（class 为空视为不限制，但模板只支持 arm64 时要求 class 显式声明 `arm64`） | `…{reason: ARCH_MISMATCH}` |
| 3 | 模板要求加速器且 `accelerationOptional=false` 时，class 提供相同种类的加速器；`accelerationOptional=true` 时缺少加速器只产生 `ConfigWarning` | `…{reason: ACCELERATOR_MISSING}` |
| 4 | 模板 `securityProfile` 被所绑定 Shard 的 Provider 支持（当前只有 `BASELINE`） | `…{reason: SECURITY_PROFILE_UNSUPPORTED}` |
| 5 | （写入时）模板非 `DEPRECATED` 且在 Team 允许列表内；class 同理 | `TEMPLATE_DEPRECATED` / `TEMPLATE_NOT_ALLOWED` / 既有 class 错误 |

示例（数值为示意，以实际 class 定义为准）：

| 模板 | class | 结果 |
|---|---|---|
| `coder-conda`（≥ 1 核 / 2 GiB，amd64/arm64） | `small`（2 核 / 4 GiB） | 通过 |
| `featured-speit-ai`（≥ 2 核 / 4 GiB，NVIDIA 可选） | `small`（无 GPU） | 通过，`ConfigWarning`（无 GPU 加速） |
| `featured-speit-ai` | `gpu-large`（8 核 / 32 GiB，1 × NVIDIA） | 通过 |
| `jupyter-speit-ai-ascend`（arm64，Ascend 必需） | `gpu-large`（amd64，NVIDIA） | `ARCH_MISMATCH` |
| `jupyter-speit-ai-ascend` | `ascend-arm64`（arm64，1 × Ascend） | 通过 |
| `featured-base`（≥ 2 核 / 4 GiB） | `tiny`（1 核 / 1 GiB） | `INSUFFICIENT_RESOURCES` |
| （`featured/dind` 的模板） | 任意 | 不能发布（`securityProfile: PRIVILEGED` 不受支持，OQ-070） |

### 7. 权限

- `template.manage`（PLATFORM 类，**不可委派，信任锚**）：创建模板、发布与撤回版本、弃用与删除。理由同 `cluster.trust.manage` 覆盖 supervisor 镜像：修改模板等于在使用它的全部工作空间中运行任意代码。
- `catalog.read`（IMPLICIT）增加 `ListTemplates`、`GetTemplate`、`ListTemplateVersions`。
- Team 侧 `defaultTemplateId`/`allowedTemplateIds` 随 `team.update`；Project 覆盖随 `project.update`；工作空间设置随 `workspace.settings.update`（不变）。

## 后果

- 正面：内容与资源正交；镜像只能来自经契约测试的固定版本；版本变化事前可见；仓库只能在 Team 允许的范围内表达偏好。
- 负面：新增两个实体与一组校验；首次启动无法使用仓库偏好，除非 SCM 支持预读；`LATEST` 默认会在下次启动自动换用新镜像（OQ-069）。
- 需同步的工件：FR-WS-007/011/015/024、FR-WS-025（新增）、FR-SCM-003、FR-TEN-008/019/020、FR-ADM-002、domain-model（Template、TemplateVersion、WorkspaceClass、TeamSettings、Project、Workspace）、state-machines §14（SM-Template）、INV-WS-011、INV-WS-015（新增）、workspace spec §5.4/§5.9（新增）与 interfaces、UC-005/028/030、UC-031（新增）、AC-WS-031~033（新增）、T-WS-18（新增）、README OQ-068/069/077。

## 补充（0.6.0）：GitHub Actions 式的版本引用、只增不减、首次启动与自助出口

上游：所有者 2026-10-21 裁决 8（"第一次启动可以选择随意的模板才对；其他模板体验参考 GitHub Action 的处置方法，模板版本也许只能递增不能递减"）；产品评审 PR-059/060/064、OQ-069。

### 1. 版本号（取代决策 1 中 `version` 为单调递增整数）

- 模板版本号为语义化版本 `MAJOR.MINOR.PATCH`；发布的版本号必须**严格大于**该模板此前发布过的任何版本（含已撤回的）；内容不可变，版本号不复用。修复问题只能发布新的更高版本（内容可以与某个旧版本相同），不能把某个引用"指回"旧版本。
- `MAJOR` 的提升表示不兼容的变化（如换用不同的镜像族、删除服务入口、提高资源要求）；平台不强制判断，由发布者按约定选择，发布页提示资源要求与入口的变化（§5）。

### 2. 引用方式（参考 GitHub Actions 的 `uses: owner/action@v4` / `@v4.1.0`；取代 `templateVersionPolicy LATEST | PINNED`）

| 引用 | 含义 | 类比 |
|---|---|---|
| `<slug>@<MAJOR>`（如 `coder-conda@2`） | 浮动到该主版本中最高的 `ACTIVE` 版本 | `actions/checkout@v4` |
| `<slug>@<MAJOR>.<MINOR>`（如 `@2.3`） | 浮动到该次版本中最高的 `ACTIVE` 补丁版本 | `@v4.1` |
| `<slug>@<MAJOR>.<MINOR>.<PATCH>`（如 `@2.3.1`） | 精确固定 | `@v4.1.0` / 提交 SHA |

- 工作空间设置、Team 默认、Project 覆盖与 `.idekube.yaml` 都以同一语法引用（字段 `templateRef`）；只写 `<slug>` 时等价于 `<slug>@<该模板当前最高的主版本>`，并在写入时展开为显式的主版本引用（因此主版本的提升永远不会自动发生）。
- 默认（OQ-069 的新默认 [Assumption]）：创建时未显式选择版本的工作空间得到浮动主版本引用。

### 3. 解析与"工作空间不降级"

- 每个工作空间记录 `templateVersionFloor`：它以当前模板启动过的最高版本。每次启动的阶段 1 解析为"满足引用、状态 `ACTIVE`、且不低于 `templateVersionFloor` 的最高版本"；没有这样的版本 → `409 TEMPLATE_VERSION_UNAVAILABLE`，详情给出引用、下限与可用版本，以及自助出口（§4）。
- 修改设置时，若新引用的解析结果低于下限（同一模板上的降级）→ `409 TEMPLATE_VERSION_DOWNGRADE`；换用**另一个**模板不受下限约束（下限随模板重置）。理由：持久 home 中由新版本工具链写入的状态（conda 环境、编辑器扩展、缓存）在旧版本上可能无法使用；"只增不减"是所有者裁决中的"也许"，作为默认采用并待 OQ-069 确认。

### 4. 撤回与自助出口（取代决策 5 中撤回与版本策略的规则；PR-060）

- **撤回**（`WITHDRAWN`，用于有安全或严重功能问题的版本）要求该模板在**同一主版本内**已有更高的 `ACTIVE` 版本（先发布修复版本再撤回），否则 `409 TEMPLATE_FIX_REQUIRED`。由此浮动引用总是向前移到修复版本，不会退回旧版本。整条主版本都需要停用时，弃用模板或在新主版本中发布修复，并由管理员通知受影响的 owner（`DeprecateTemplate` 与撤回响应列出受影响数）。
- 启动被拒时的出口（全部在 MS-01 可用，FR-WS-024 (2) 中模板、模板参数与 class 三项提前为 P0）：

| 被拒原因 | 自助出口（owner 经 `UpdateWorkspaceSettings`，`workspace.settings.update`） | 控制台 |
|---|---|---|
| 精确固定的版本被撤回（`TEMPLATE_VERSION_WITHDRAWN`） | 把引用改为浮动主版本或修复版本（不是降级） | 一键"改用修复版本 x.y.z" |
| 浮动引用解析到的新版本提高了资源要求，与工作空间的 class 不兼容（`TEMPLATE_CLASS_INCOMPATIBLE{INSUFFICIENT_RESOURCES}`） | (a) 换用满足要求的 class；(b) 把引用精确固定到下限版本（当前已在使用的版本，不是降级） | 两个选项并列，显示各自的资源与配额影响 |
| 新版本有缺陷（启动后不可用） | 精确固定到下限版本之前无法回退（不降级）；出口为换用另一个模板，或等待发布者发布修复版本；管理员可代为撤回该版本（发布修复后） | 显示"联系模板维护者"与版本说明 |

- 平台管理员可经 `workspace.settings.update`（platform-admin 持有全部 Team 的 owner 等价权限）代为修改，审计照常。

### 5. 发布时的影响预览（PR-060 (2)）

- `PublishTemplateVersion` 计算"浮动引用将解析到该新版本、而其有效 class 将不满足新要求"的工作空间数；大于 0 时要求 `confirmImpact = true`，否则 `409 TEMPLATE_PUBLISH_CONFIRMATION_REQUIRED{affectedWorkspaces, affectedTeams}`（与 FR-WS-024 (3) 修改 Team 默认 class 时的确认同构）。
- 下次启动将升级版本时，控制台在工作空间卡片与启动按钮旁显示"下次启动将从 2.3.1 升级到 2.4.0"与版本说明（`releaseNotes`），开发者可在启动前选择精确固定到当前版本（PR-064 (b)）。

### 6. 创建与首次启动；`init` 任务（PR-059、PR-067）

- **创建时可以选择任意允许的模板**（所有者裁决 8"第一次启动可以选择随意的模板才对"）：创建请求中显式给出的模板引用记为工作空间自身的设置（来源 `SETTINGS`），受 Team 允许列表约束；**未选择时不提交该字段**（控制台不把预填的默认值作为显式值提交），工作空间继承 Project、Team 或平台默认，仓库偏好在其被读到之后的下一次启动生效（`ConfigChangePending`，决策 4 不变）。
- SCM 插件支持读取单个文件时，控制台在用户输入或选择仓库后预读 `.idekube.yaml` 的偏好并显示"仓库建议使用模板 X"，由用户确认（确认即为显式选择）；预读仍为 P1，MS-01 内置 SCM 插件是否具备该能力为 Unknown（验证方式：T-SCM 任务卡开始前核实 GitHub/GitLab 插件的 `GetFile`）。
- 首次启动之后才换用模板时，home 不会按新模板重新初始化（ADR-0023 C3），设置写入的响应带警告 `HOME_NOT_REINITIALIZED`，并提供一次性选项（ADR-0023 补充 0.6.0 §4）。
- `init` 任务每个工作空间只成功执行一次（完成标记在持久目录中），因此只适合产物位于 `persistentDir` 内的步骤；系统级安装（`apt-get`、`dnf`、`apk`、`sudo …`）的结果在停止后丢失，应放在 `command` 中或由模板镜像提供。控制面在 `init` 中检出典型的系统级安装命令时产生 `ConfigWarning`（P1）；版本或模板变化不重跑 `init`。

### 7. 审计事件名（PR-071 (2)）

- 统一为 `workspace.template.created|updated|deprecated|undeprecated|deleted` 与 `workspace.template.version_published|version_withdrawn`（domain-model 的写法）；UC-031 与 OQ-048 同步。正式术语名称裁决（OQ-068）后与 proto、UI 一次性替换。

## 补充（0.6.3）：只写 slug 的 LATEST 语义与 WorkspaceTemplate 改名清单

上游：所有者 2026-10-17 对 OQ-068（"WorkspaceTemplate"）与 OQ-069（"LATEST"）的裁决（ADR-0034 决策 4/5）；产品评审 PR-073、架构评审 ARCH-102（2026-10-23）。

### 1. 引用的存储与解析（取代补充 0.6.0 §2 中"写入时展开"的规则）

| 引用 | 存储 | 每次启动的解析 |
|---|---|---|
| `<slug>`（未固定，**默认**） | 原样保存为 `<slug>`，不展开 | 该模板最新的 `ACTIVE` 版本（**可跨主版本**），且不低于 `workspaceTemplateVersionFloor` |
| `<slug>@<MAJOR>` / `@<MAJOR>.<MINOR>` | 原样 | 范围内最高的 `ACTIVE` 版本，不低于下限（不变） |
| `<slug>@<MAJOR>.<MINOR>.<PATCH>` | 原样 | 精确固定（不变） |

- 同一语法与同一语义适用于工作空间设置、Team 默认（`defaultWorkspaceTemplateRef`）、Project 覆盖与 `.idekube.yaml`：任何一层只写 slug 都表示 LATEST；"未固定"与"`@MAJOR`"因此可以区分。
- 不降级不变：以 `3.0.0` 启动过之后改为 `@2` → `409 WORKSPACE_TEMPLATE_VERSION_DOWNGRADE`。
- **跨主版本的可见性**（PR-073 Decision Question 1 的推荐 (a)，不另设确认步骤）：下次启动的解析结果主版本高于 `workspaceTemplateVersionFloor` 的主版本时，`next_start_settings.workspaceTemplate` 带 `majorUpgrade = true`；控制台在工作空间卡片与启动按钮旁以区别于次版本的显著提示显示"下次启动将从 2.4.1 升级到 3.0.0（主版本）"与版本说明，并提供"固定到当前版本（`@2.4.1`）"的一键操作；CLI `idekube ws start` 与经 IDE URL 触发的启动（启动页）显示同一提示。升级发生后不可回退（不降级），因此提示是唯一出口；撤回条件：dogfood 中出现主版本自动升级导致的环境损坏时，改为"跨主版本需 owner 确认"（`SETTING_CONFIRMATION_REQUIRED` 同构）。
- **发布影响确认**：`PublishWorkspaceTemplateVersion` 的受影响集合包含"只写 slug、发布后将解析到新版本"的工作空间（新主版本发布时即全部未固定的工作空间），与浮动引用同样计入 `affectedWorkspaces`；发布新主版本时，响应另给出 `latestFollowers`（只写 slug 的工作空间数），控制台在发布确认页显示"将有 N 个工作空间在下次启动时升级到新主版本"。
- **`remedies[]`**：`USE_FLOATING_REF` 改名为 `USE_LATEST_OR_RANGE_REF`（改为只写 slug 或浮动范围引用）；其余出口不变。
- 补充 0.6.0 §4 表中"浮动引用解析到的新版本提高了资源要求"同样适用于只写 slug 的引用。

### 2. 已知风险（所有者裁决接受）

模板发布者的一次错误（或被攻破的发布）会在下次启动时作用于全部未固定的工作空间；发布影响确认与撤回（需先有修复版本）是闸门，精确固定是开发者侧的出口。

### 3. 改名清单（ADR-0034 决策 4：英文标识统一为 WorkspaceTemplate，不并存两种拼写；对照 WorkspaceClass 的既有写法）

| 种类 | 旧名 | 新名 |
|---|---|---|
| 实体 / Go 类型 / proto 消息 | `Template`、`TemplateVersion`、`Template*`（如 `TemplateStatus`、`TemplateParameterSpec`、`TemplateImpact`、`TemplateClassValidator`、`TemplateCatalogStatus`） | `WorkspaceTemplate`、`WorkspaceTemplateVersion`、`WorkspaceTemplate*` |
| 服务与 RPC | `TemplateService`；`CreateTemplate`、`GetTemplate`、`ListTemplates`、`UpdateTemplate`、`DeprecateTemplate`、`DeleteTemplate`、`PublishTemplateVersion`、`WithdrawTemplateVersion`、`ListTemplateVersions`、`CountTemplateImpact` | `WorkspaceTemplateService`；RPC 名中的 `Template` 一律改为 `WorkspaceTemplate` |
| 表与列 | `templates`、`template_versions`；`template_id`、`template_ref`、`template_version`、`template_version_floor`、`template_parameters`、`default_template_ref` | `workspace_templates`、`workspace_template_versions`；`workspace_template_id`、`workspace_template_ref`、`workspace_template_version`、`workspace_template_version_floor`、`workspace_template_parameters`、`default_workspace_template_ref` |
| JSON/配置字段 | `templateId`、`templateRef`、`templateVersion`、`templateVersionFloor`、`templateParameters`、`defaultTemplateRef`、`allowedTemplateIds`；`.idekube.yaml` 的 `template`/`parameters` | `workspaceTemplateId`、`workspaceTemplateRef`、`workspaceTemplateVersion`、`workspaceTemplateVersionFloor`、`workspaceTemplateParameters`、`defaultWorkspaceTemplateRef`、`allowedWorkspaceTemplateIds`；`.idekube.yaml` 的 `workspaceTemplate`/`parameters` |
| 权限 | `template.manage` | `workspacetemplate.manage`（与 `workspaceclass.manage` 同构） |
| 审计 / 领域事件 | `workspace.template.*`、`template.*` | `workspace_template.*`（与 `workspace_class.*` 同构） |
| 错误原因 | `TEMPLATE_*`（如 `TEMPLATE_CLASS_INCOMPATIBLE`、`TEMPLATE_VERSION_WITHDRAWN`） | `WORKSPACE_TEMPLATE_*` |
| condition | `TemplateDeprecated`、`TemplateVersionWithdrawn` | `WorkspaceTemplateDeprecated`、`WorkspaceTemplateVersionWithdrawn` |
| 状态机 ID | `SM-Template` | **保留 ID**（PRD 标识符只增不改）；标题为"SM-Template（WorkspaceTemplate）" |
| 保留不改 | 已删除的旧标识符（`templateVersionPolicy`、`pinnedTemplateVersion`、`defaultTemplateId`、`TEMPLATE_LAST_ACTIVE_VERSION`）只出现在删除说明中；中文术语"模板"；ADR 原文（含 ADR-0025 正文与补充 0.6.0、ADR-0034）不改写，按本表读取 | — |

常设检查"删除或改名的标识符无残留"加入上表旧名（traceability §6）。
