# ADR-0034：所有者对 Open Questions 的裁决（0.6.2）中改变设计的部分

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed（0.6.2 新增）。记录所有者 2026-10-17 对 README §5 Open Questions 的逐条评论中改变既有设计的裁决；只给出决定与受影响条文，不展开新机制。**修改** ADR-0028 决策 6 中"Agent 无集群级权限"的目标、ADR-0031 决策 3 中"Gateway 只向外拨号连接控制面"的推论（方向见决策 2）、ADR-0025 补充 0.6.0 中模板引用的默认值与名称。**0.6.3：决策 2 superseded by [ADR-0035](ADR-0035-gateway-via-shard-agent.md)**（所有者 2026-10-17 裁决：Gateway 连接 Agent 鉴权；Agent 只有 namespace 内的权限，不授予任何集群级权限）；决策 4/5 的完整规则与改名清单见 ADR-0025 补充 0.6.3；决策 8 中 `primaryEmail` 的已验证规则见 FR-IAM-015（0.6.3，PR-075）；补充 0.6.5：配额空值解析与逐级钳制（PR-081、ARCH-111）；补充 0.6.6：配额与设置统一采用组织层级策略继承模型；均见文末 |
| 日期 | 2026-10-17 |
| 关联需求 | FR-WS-003, FR-WS-011, FR-WS-025, FR-NET-011, FR-NET-012, FR-RT-013, FR-ADM-006, NFR-SEC-011, FR-STO-008/009 |
| 上游 | 所有者评论 `reviews/comments/README.json`（OQ-014/034/035/040/044/045/068/069/074/082 等） |

## 决策

1. **实例历史保留 1 年**（OQ-014）：`workspace_instances` 中终态实例的记录保留 1 年，超过者由 controller 定期清理（审计事件另按审计保留期）。
2. **Gateway 由 Shard Agent 操控，Agent 负责与控制面联系**（OQ-034、OQ-044）：方向确定为 Gateway 只与本 Shard 的 Agent 通讯并接受其操控，由 Agent 与控制面联系；允许授予 Agent 必要的集群级权限，尤其是与 Gateway 通讯并控制 Gateway 所需的权限。具体协议、Gateway 的配置与撤销来源如何经 Agent 转送、`GatewayService` 的去留**待下一轮设计**（新 ADR）；在此之前现有 `GatewayService` 直连控制面的条文作为过渡基线保留。
3. **多 Shard 在 MS-02 交付**（OQ-045）：多 Shard 由 P2/MS-03 前移为 P1/MS-02，从 MS-01 起按多 Shard 设计（数据模型、调度、Gateway 按 Shard 已具备）。
4. **模板正式名为 WorkspaceTemplate**（OQ-068）：英文标识统一使用 WorkspaceTemplate（中文仍称"模板"）；proto、表名与 Go 符号在实现时一次性使用该名字（如 `WorkspaceTemplateService`、`workspace_templates`），不并存两种拼写。Team 级模板不允许（OQ-077）。
5. **模板版本默认 LATEST**（OQ-069）：未显式固定版本的工作空间（只写 `<slug>`）在每次启动时跟随该模板最新的 `ACTIVE` 版本（可跨主版本）；显式写 `@MAJOR`/`@MAJOR.MINOR`/`@MAJOR.MINOR.PATCH` 时行为不变；工作空间不降级不变。
6. **孤儿队列**（OQ-074）：无 DB 记录的卷与快照对象登记后进入"孤儿队列"，由平台管理员处置（收养、保留或显式删除），一律不自动删除（与 ADR-0027 一致，只是命名）。
7. **实时活动与后台活动**（OQ-082）：参考 Colab，活动分为"实时活动"（有人在线连接时的交互流量）与"后台活动"（无人连接时的服务端任务）两种能力；二者都是可按需调节的资源/能力（例如由 Team 或 WorkspaceClass 决定是否允许后台活动保持运行）；**默认只把实时活动记为活动**（维持 0.5.0 起的行为）。后台活动能力的配置方式待后续设计。
8. **其他**：Gateway 运维访问日志降为 P2、默认关闭（OQ-035）；platform-admin 可把用户 `primaryEmail` 改为任意邮箱，新值在验证前按未验证处理（OQ-040）；不兼容 `.gitpod.yml`，仓库配置使用平台自有格式（OQ-002）。

## 后果

- 决策 2 改变了 Gateway 与控制面之间的连接方向，是下一轮设计的重点；在新 ADR 之前，相关条文（ADR-0026、gateway interfaces §2、C-006 推论）仍按现状实现。
- 决策 3 使 MS-02 的范围扩大；AC-NET-011 的多 Shard 部分、AC-RT-015/017/018 与 FS-034~045 随之前移（milestones 已注明，逐条 AC 的里程碑列在下一轮统一修订）。

## 补充 0.6.4（所有者 2026-10-17 对 OQ-083/084 的裁决）

本补充不改变决策 7、8 的方向，只给出当时留待设计的部分；不新增 ADR。

1. **决策 7 的配置方式**（OQ-084，所有者 2026-10-17："Team Owner设置，Platform Admin也可以设置"）：后台活动能力是 Team 配额项 `allowBackgroundActivity`（布尔，FR-TEN-006、FR-WS-026），沿用既有配额模型而不新增授权机制——平台默认 `false`、平台上限默认 `true`（platform-admin 在平台配置中设置）；写入权限为 owner 专有的 `quota.update`，platform-admin 以 owner 等价权限（ADR-0017 Q1）可为任何 Team 设置；子 Team 继承且不得超过父 Team。WorkspaceClass 不参与授予（决策 7 中"例如由 Team 或 WorkspaceClass 决定"的 WorkspaceClass 选项不采用）。
   - 备选：放在 `TeamSettings`（`team.update`，owner 与 admin 均可写）——与裁决"Team Owner设置"不符，且后台活动是资源能力，归入配额更一致；按工作空间单独申请并计数（如 `maxBackgroundWorkspaces`）——需要新增申请流程与原子预留，当前没有需求依据，留待演进。
   - 判定来源（Supervisor 上报的 CPU 使用）为 [Assumption]，在 MS-03 任务卡评审时验证。
2. **决策 8 的邮箱验证**（OQ-083，所有者 2026-10-17："不提供，将OIDC视为验证；未来可能提供"）：不提供平台自有的邮箱验证流程；邮箱的已验证状态只来自身份源（FR-IAM-015：外部 IdP（OIDC 等）按 `emailVerifiedPolicy`，local 按管理员写入）；决策 8 中"新值在验证前按未验证处理"的"验证"即指与某个已验证 Identity 的邮箱一致。验证流程记为未来可能提供，届时另立 ADR。

## 补充 0.6.5：配额空值的解析与逐级钳制（PR-081、ARCH-111）

本补充不改变补充 0.6.4 第 1 条的方向，只补全"子 Team 继承且不得超过父 Team"的解析规则，适用于全部配额项（数值与布尔能力项）：

1. **空值**：子 Team 取父 Team 的有效值，根 Team 取平台默认。
2. **逐级钳制**：根 Team 有效值 = min(自身 ?? 平台默认, 平台上限)；子 Team 有效值 = min(自身 ?? 父有效, 父有效)；布尔按 false < true。写入时的 `QUOTA_EXCEEDS_PARENT_LIMIT`/`QUOTA_EXCEEDS_PLATFORM_LIMIT` 校验不变；父级或平台上限下调后，下级已有的覆盖值保留但不生效（`QuotaView.override` 仍显示，`effective` 为钳制后的值）。数值配额的预留时祖先聚合校验（FR-TEN-015）不变。
3. 备选（未采用）：下调时拒绝并要求先清理下级——会让 platform-admin 收紧平台上限依赖逐个修改下级，运维代价大。
4. 同步：FR-TEN-015、FR-WS-026、domain-model Quota/OWN-12、tenancy spec Quota Service 与 interfaces、AC-WS-035 (2)、AC-TEN-015。

## 补充 0.6.6：配额与设置继承统一采用"组织层级策略继承"模型（所有者 2026-10-18："使用成熟的商业模型"）

本补充把补充 0.6.5 的配额规则推广为配额（Quota）与 Team 设置（TeamSettings）共用的唯一继承模型，不改变既有字段与权限。

1. **参照的模型**（按常识，不做外部调研）：云厂商与商业 SaaS 的组织层级策略继承——AWS Organizations（组织 → OU → 账号，SCP 作为上限，有效权限为各级交集）、Google Cloud 资源层级的组织政策（组织 → 文件夹 → 项目，未设置即继承上级）、Azure 管理组；平台层的数值采用 AWS Service Quotas / GCP 配额式的"默认值 + 可调上限"。共同点：上级为下级设上限，下级只能在上限内收紧，未设置则继承，有效值沿层级自上而下计算。
2. **层级**：平台（根）→ 根 Team → 子 Team → …。平台对每个字段给出"平台默认"（根 Team 未设置时继承的值）与"平台上限"（任何 Team 可设置的最大值，只适用于有上限的字段）。
3. **字段分三类，一种继承算法**（每个字段：本级设置了就用本级值，否则继承父级有效值；根 Team 的父级有效值 = 平台默认）：
   - **上限类**（数值配额、布尔能力项 `allowBackgroundActivity`、受上限约束的设置 `inactivityTimeout`、`maxRunningDuration`）：有效值 = min(本级值 ?? 父有效, 父有效)，根 Team 为 min(本级值 ?? 平台默认, 平台上限)，布尔按 false < true；写入超过父有效值或平台上限 → 配额为 `QUOTA_EXCEEDS_PARENT_LIMIT`/`QUOTA_EXCEEDS_PLATFORM_LIMIT`，设置为 `SETTING_EXCEEDS_PARENT_LIMIT`/`SETTING_EXCEEDS_PLATFORM_LIMIT`（均为既有错误原因）。
   - **集合类**（`boundClusterIds`、`clusterSelector`、`allowedWorkspaceClassIds`、`allowedWorkspaceTemplateIds`）：有效值 = (本级值 ?? 父有效) ∩ 父有效；写入不是父有效值的子集即拒绝（`SETTING_NOT_SUBSET_OF_PARENT`）。
   - **偏好类**（其余无约束字段）：有效值 = 本级值 ?? 父有效 ?? 平台默认，不钳制。
   - 上级收紧后，下级已有的覆盖值保留但不生效（`effective` 为钳制或求交后的值，`override` 原样显示）；不级联改写下级。
4. 数值配额在预留时同时校验自身与全部祖先的子树聚合（FR-TEN-015，INV-TEN-011）不变——这一点对应商业模型中"父级配额是子树共享池"的做法。
5. 同步：FR-TEN-015/019、FR-WS-026、domain-model（Quota、TeamSettings、OWN-12）、tenancy spec（Quota Service、Settings Service）、ADR-0010 状态行。
