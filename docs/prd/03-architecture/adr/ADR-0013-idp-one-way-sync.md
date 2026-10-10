# ADR-0013：IdP 单向同步（不提供 SCIM）

| 项目 | 值 |
|---|---|
| 状态 | proposed；决策第 3 条的映射目标由 [ADR-0017](ADR-0017-authorization-model-v2.md) 决策 7 扩展（附加角色映射、可选开启的平台角色映射）；原有规则不变 |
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
