# ADR-0012：工作空间流量全部认证（取消匿名公开端口）

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed |
| 日期 | 2026-10-10 |
| 关联需求 | C-016, G-007, FR-WS-009, FR-NET-003, FR-NET-004, FR-TEN-008, INV-WS-013, NFR-SEC-003, C-008 |
| 取代 | [ADR-0005](ADR-0005-workspace-network-access.md) 决策第 2 条中"`public` 端口不要求凭据"一句 |
| 上游 | 用户 2026-10-10 对 OQ-010 的裁决："workspace不允许公开端口，一定要通过auth访问" |

## 背景

0.2.0 基线允许 `public` 可见性的端口被匿名访问（FR-NET-004，P1），由 Team 设置 `allowPublicPorts` 开启（默认关闭），Gateway 对 `public` 端口跳过认证、只做采样审计（ADR-0005 决策 2、gateway spec §5.2）。用户裁决：工作空间不允许公开端口，所有访问必须经过认证。需要决定：如何在模型、接口与 Gateway 管线中彻底去掉匿名路径，以及对"分享预览"等场景的影响。

## 决策驱动因素

1. C-016（由本裁决新增）：不得存在匿名访问路径，也不得存在可开启匿名访问的开关。
2. 审计可归因（C-008）：每次访问都应能归因到一个 Principal；采样审计不再需要。
3. 攻击面：匿名预览 URL 易被滥用（钓鱼页托管、挖矿/代理服务、对外暴露内网服务）。
4. 简单性：去掉 Gateway 中的旁路分支、`allowPublicPorts` 设置及其继承规则、采样审计配置。

## 备选方案

| 方案 | 评估 |
|---|---|
| P1 保留 `public`，由 Team 设置开启、默认关闭（0.2.0 默认假设） | 用户已否决 |
| P2 用带签名、限时的分享链接替代 `public` | 持链接者对平台仍是匿名（无 Principal），本质仍是匿名访问路径，违反 C-016；否决 |
| P3 仅 platform-admin 可开启的全局开关 | 违反"一定要通过 auth 访问"与 C-016"不提供开关"；否决 |
| P4（选定）彻底取消匿名访问：端口可见性只有 `private` 与 `team`，所有入口统一认证 | 满足裁决；需要分享的场景通过 Team 成员关系（`team` 可见性）实现 |

## 决策

1. **可见性**：`PortExposure.visibility ∈ {private, team}`；DB `CHECK` 约束；proto `Visibility` 枚举不再含 `PUBLIC`（v1 开发期允许破坏性变更）。
2. **API 与配置**：`Visibility` 枚举删除 `PUBLIC`，`ExposePort`/`UpdatePortVisibility` 收到非法取值返回 `INVALID_ARGUMENT`；原 reason `PUBLIC_PORTS_DISABLED` 随之删除（v1 开发期允许破坏性变更，不保留死契约）；`.idekube.yaml` 中 `visibility: public` 按 `private` 处理并产生 `ConfigWarning`；删除 `TeamSettings.allowPublicPorts`（及其 DB 列、proto 字段、配置默认值）。
3. **Gateway 管线**：认证 → 授权 → 审计 → 转发为唯一路径，不存在按可见性跳过认证的分支（INV-WS-013）；IDE、所有端口、SSH、CLI 隧道一视同仁；工作空间启动进度页需要认证，其状态来自 Gateway 本地路由表（`/_idk/status`，同样需要该工作空间的访问凭据），不再调用 server 的公开状态端点；404/502/503 等错误页不包含工作空间信息。
4. **审计**：所有访问授予与拒绝全量审计（取消 `public` 端口的采样审计及 `gateway.audit.sampleRate` 配置）；审计单位与去重见 ADR-0014。
5. **ADR-0005 的凭据方案 A2 不变**：per-workspace 短期 JWT cookie（`Domain` 仅限工作空间 host）与 Bearer PAT 换取仍是唯一凭据来源。

## 后果

- 正面：攻击面缩小；每次访问可归因；Gateway 与 TeamSettings 更简单。
- 负面：无法把预览分享给 Team 外的人；外部服务（如 SCM webhook、第三方 OAuth 回调到工作空间内的开发服务器）无法直接回调工作空间端口，需改用 CLI 端口转发（FR-NET-006）到本地调试。
- 残余风险：工作空间内用户自行运行的出站隧道（第三方内网穿透服务）不经过 Gateway，可绕开 C-016 的意图；平台不检测此类行为，需要时以 Team 出站策略（NFR-SEC-004 的出站限制）约束。该风险已在 README §5 的 OQ-010 裁决记录中明示，是否需要额外控制由用户决定。
- 需同步的工件：C-016、G-007、FR-WS-009、FR-NET-003/004、FR-TEN-008、PortExposure 实体、INV-WS-013、workspace/tenancy/gateway spec 与 interfaces、system-context 信任边界、data-flow §3、UC-009、AC-WS-009、AC-NET-004、T-NET-03/09。
