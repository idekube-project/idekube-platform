# ADR-0013：IdP 单向同步（不提供 SCIM）

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed；决策第 3 条的映射目标由 [ADR-0017](ADR-0017-authorization-model-v2.md) 决策 7 扩展（附加角色映射、可选开启的平台角色映射）；原有规则不变；0.3.6 补充**改变决策 4**：因 IdP 停用而挂起的用户在 IdP 重新启用后自动解封；映射移除安全阀；**0.7.0：决策 2 中"`User.primaryEmail` 是 `linkByEmail` 的关联键"的理由 superseded by [ADR-0037](ADR-0037-realm-isolated-identity.md)**（自动关联删除；"同步不改写 `primaryEmail`"的规则不变，理由改为 `primaryEmail` 由管理员与首次登录确定、是邮件通知的收件地址）；跨 realm 迁移后的用户不再由源 IdP 的重新启用自动解封（ADR-0037 决策 7.4） |
| 日期 | 2026-10-10 |
| 关联需求 | FR-IAM-003, FR-IAM-007, FR-IAM-008, FR-IAM-009, FR-IAM-014, FR-TEN-002, INV-TEN-002, INV-TEN-014, NG-012, A-008, UC-002, UC-023 |
| 取代 | [ADR-0002](ADR-0002-identity-provider-abstraction.md) 末尾"SCIM 用户供应（OQ-011）不在本 ADR，留 P2"一句 |
| 补充 | [ADR-0007](ADR-0007-plugin-mechanism.md) 决策第 2 条的宿主分配：`identity.provider.v1` 的目录方法亦由 controller 宿主调用 |
| 上游 | 用户 2026-10-10 对 OQ-011 的裁决："不需要，直接从IdP单向同步" |

## 背景

0.2.0 中，IdP 组 → Team 成员身份的映射只在登录时同步（FR-IAM-009，P1），SCIM 用户供应留作 P2（OQ-011）。用户裁决不做 SCIM，而是由平台直接从 IdP 单向同步。需要决定：同步的触发方式、同步哪些数据、与手动管理的成员身份如何共存、如何发现并处置 IdP 中已停用的用户、在哪个进程执行，以及如何防止 IdP 异常导致大规模误停用。

## 决策驱动因素

1. 单向：IdP 是用户与组信息的权威；平台从不向 IdP 回写，也不暴露入站供应接口（NG-012）。
2. 停用及时性：离职用户在平台上的访问应在有界时间内终止，而不仅在其会话过期时。
3. 网络方向：企业 IdP（尤其 LDAP）常在内网；平台主动拉取（出站）比接收推送（入站）更易部署，也适合气隙环境（G-011）。
4. 规模：C-015（≤ 10,000 用户）下周期全量拉取可行。
5. 不破坏 tenancy 不变量：最后一个 owner 保护（INV-TEN-002）、手动成员身份不被覆盖。
6. 安全阀：IdP 配置错误（如搜索根写错返回空集）不得导致全体用户被停用。

## 备选方案

| 方案 | 评估 |
|---|---|
| S1 SCIM 2.0 服务端（IdP 推送） | 用户已否决；需要可被云端 IdP 访问的入站端点与令牌管理；各 IdP 的 SCIM 方言不一 |
| S2 仅登录时依据 claims 同步（0.2.0 现状） | 最简单；但组变更只在下次登录生效，停用只在会话过期（最长 30 天）后生效 |
| S3（选定）S2 + 可选的周期目录拉取（插件能力 `directorySync`）+ 安全阀；不支持目录拉取的 IdP 以会话最长存活限定停用延迟 | 满足单向同步；停用延迟有界；对 IdP 只读 |
| S4 双向同步（平台变更写回 IdP） | 违反"单向"；需要 IdP 写权限；否决 |

## 决策

1. **两种触发**：
   - 登录时：以 `CompleteAuth` 返回的 `ExternalIdentity` 更新该 Identity 属性与组快照，并应用组映射（所有支持组的 IdP）。
   - 目录同步：对声明 `supports_directory_sync` 的 IdP（内置 LDAP 插件为首个实现；OIDC 无标准目录接口，需厂商专用插件），按 `directorySync.interval`（默认 1 h [Assumption]）与管理员手动触发，调用新增可选 RPC `ListDirectory`（server-streaming，分页由插件处理）全量拉取用户（`subject`、email、显示名、组、`disabled`）。
2. **同步内容**：只更新已关联的 Identity（属性、组快照、`lastSyncedAt`）与由映射产生的 Membership；`User.primaryEmail` 不被同步改写（它是 `linkByEmail` 的关联键）；不预创建从未登录的用户 [Assumption，OQ-030]。
3. **组映射规则**（FR-IAM-009，INV-TEN-014）：只增删改 `source=IDP_MAPPING` 且 `sourceProviderId` 为本 IdP 的行；已有 `MANUAL` 或其他 IdP 映射的行不覆盖、记录冲突；多映射取最高角色；映射角色 ∈ {admin, member, auditor}，不可映射 owner [Assumption，OQ-030]（因此同步永不触碰 INV-TEN-002）；目标 Team 不存在/非 ACTIVE/为个人 Team 时跳过；映射行在平台内只读（`MEMBERSHIP_MANAGED_BY_IDP`）。
4. **停用处置** [Assumption，OQ-029]：仅当本次拉取完整成功（所有分页成功、无错误）时才执行停用检测；IdP 中不存在或 `disabled` 的已关联用户 → 其 Identity 置 `DISABLED`；若用户已无 `ACTIVE` 的 Identity → User `SUSPENDED`（reason `IdpDeprovisioned`，复用 FR-IAM-008 的撤销与停止链路）；IdP 恢复后 Identity 自动恢复为 `ACTIVE`，但 User 不自动解除挂起。
5. **安全阀**：本次拟停用的 Identity 数 / 该 IdP 已关联 Identity 数 > `maxDeprovisionRatio`（默认 10% [Assumption]）时，跳过停用步骤（其余更新照常），运行记录标记 `DEPROVISION_HELD`，告警；platform-admin 审阅后可确认执行。拉取失败或不完整 → 本次运行失败，不做任何停用，下周期重试。
6. **无目录能力的 IdP**：以 IdP 级 `sessionMaxAge`（默认 24 h [Assumption，OQ-029]）限定该 IdP 签发会话的绝对寿命（覆盖全局 `refreshAbsoluteTTL` 的较小者），使停用最迟在该时长内经重新登录被 IdP 拒绝。
7. **执行位置**：目录同步是全局任务，由持有 `global_lease` 的 controller 副本执行（与 ADR-0006 一致）；controller 因此也加载 `identity.provider.v1` 插件，但只调用 `Describe`/`Health`/`ListDirectory`。同步按用户分批、每用户一个短事务（Identity 更新 + 映射应用 + 审计 outbox），不使用跨全体用户的大事务；每次运行写一条 `idp_sync_runs` 记录。同一 IdP 同时只有一个运行（全局租约保证）；与登录时同步的并发由 Membership 行锁与幂等的差集计算保证。
8. **接口演进**：`identity.provider.v1` 接口版本 1.0 → 1.1（只新增可选 RPC 与描述字段）；未实现 `ListDirectory` 的插件返回 `UNIMPLEMENTED`，宿主据 `supports_directory_sync=false` 不调用。

## 后果

- 正面：组成员关系与停用在有界时间内反映 IdP 状态（目录同步：≤ 同步周期 + 撤销传播 60 s；无目录能力：≤ `sessionMaxAge`）；无入站供应接口；对 IdP 只读。
- 负面：周期全量拉取对 IdP 有负载（分页、可配置周期）；OIDC IdP 若无厂商插件只能依赖登录时同步与 `sessionMaxAge`，后者使用户约每 24 h 经一次 IdP 重定向（SSO 下通常无感）；映射成员身份不能由 Team 管理员在平台内直接移除（紧急情况用平台级挂起）。
- 需同步的工件：FR-IAM-009/014、NG-012、A-008、Identity/IdentityProvider/Membership 实体、SM-User、INV-TEN-014、identity 与 tenancy spec/interfaces、plugin-framework 扩展点表、UC-002/023、AC-IAM-009/014、FS-029、T-IAM-09/10/11。
- 开放：停用处置与传播延迟（OQ-029）；是否预创建用户、映射角色上限（OQ-030）。

## 补充（0.3.6）：IdP 重新启用后自动解封、映射移除的安全阀

上游：用户 2026-10-10 在 `reviews/comments/README.json` 中对 OQ-029 的批注（"信任 IdP 的判断，如果 IdP 允许登陆用户就能够登陆；当同步启用的时候，只从 IdP 更新用户权限，并当用户被禁用的时候，禁用用户；如果用户后续被 IdP 启用并能够登陆，就自动解封"），2026-10-15 经主会话确认采纳为裁决，限定为只对因 `IdpDeprovisioned` 挂起的用户自动解封；OQ-030 的批注（"✅"，确认默认）；用户 2026-10-15 对 REL-021 的处理要求（映射移除纳入安全阀、区分组声明缺失与空集合、IDP_MAPPING 来源的移除把 DELETE 降级为 STOP）。

1. **改变决策 4**（不再"User 不自动解除挂起"）：User 增加 `suspensionSource ∈ {MANUAL, IDP_DEPROVISIONED}`。因 IdP 停用而挂起的用户（`suspensionSource = IDP_DEPROVISIONED`），在以下任一情况发生时由系统自动解封为 `ACTIVE`（SM-User 新转换）：
   - 目录同步完整成功，且显示该用户在该 IdP 中存在并已启用（Identity 回到 `ACTIVE`）；
   - 用户经该 IdP 成功完成认证（IdP 允许其登录即视为已重新启用）。此时登录不再以 `IAM_USER_SUSPENDED` 拒绝，而是先自动解封再继续。
   人工挂起（`MANUAL`）永不自动解除；管理员对已因 IdP 停用而挂起的用户再执行挂起时，`suspensionSource` 改为 `MANUAL`。自动解封不自动恢复工作空间，审计 `user.unsuspended{actor: SYSTEM, reason: IdpReenabled}`。OQ-029 由此 decided。
2. **组声明缺失与空集合**：登录时同步只有在 IdP 明确返回了组声明（`ExternalIdentity.groups_present = true`）时才移除映射行；未返回组声明（例如 IdP 因组过多改用超额指示 [Assumption：以 Microsoft Entra ID 的 groups overage 为例，需按目标 IdP 核实]）时，只做新增与属性更新，不做任何移除。`DirectoryEntry` 同样带 `groups_present`。
3. **映射移除的安全阀**：
   - 目录同步：本次运行拟移除的映射行（成员身份与角色绑定）数 / 该 IdP 现有映射行数 > `directorySync.maxMappingRemovalRatio`（默认 10% [Assumption，A-012]）→ 跳过移除步骤（新增与属性更新照常），运行状态 `MAPPING_REMOVAL_HELD`，告警，持有 `idp.sync` 者确认后执行。
   - 登录时同步：在 `identity.groupMapping.loginRemovalWindow`（默认 1 h）内由登录触发的映射移除累计超过 `loginRemovalLimit`（默认 50 [Assumption，A-012]）→ 暂停登录时移除（新增照常），告警，确认后恢复。
4. **移除来源为 IDP_MAPPING 时 DELETE 降级为 STOP**：因 IdP 映射变化而移除成员身份时，目标 Team 的 `memberRemovalPolicy = DELETE` 按 `STOP` 执行（工作空间停止、保留），`TRANSFER_TO_OWNER` 不变；只有人工移除才按 `DELETE` 执行。
5. OQ-030（不预创建用户；映射角色 ∈ {admin, member, auditor}）经用户确认，去除假设标注。
