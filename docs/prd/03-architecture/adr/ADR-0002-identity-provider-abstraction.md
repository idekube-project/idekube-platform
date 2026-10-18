# ADR-0002：身份源抽象——内置 Identity Broker + IdP 插件接口

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed；**末尾"SCIM 用户供应留 P2"一句 superseded by [ADR-0013](ADR-0013-idp-one-way-sync.md)**（2026-10-10，用户裁决 OQ-011）。**0.7.0：决策中 Identity Broker 职责里的 `linkByEmail`，以及备选方案分析中"多 IdP 并存与身份关联在一个模型内"的身份关联部分，superseded by [ADR-0037](ADR-0037-realm-isolated-identity.md)**（身份按 realm 隔离，删除跨身份源的关联；Broker 的 `ExternalIdentity → Identity/User` 映射改为 realm 内的 JIT 与用户名生成规则）。其余部分仍有效 |
| 日期 | 2026-10-10 |
| 关联需求 | FR-IAM-001, FR-IAM-002, FR-IAM-003, FR-IAM-007, FR-IAM-009, G-002, UC-002, UC-013 |

## 背景

用户要求身份源可配置、可插拔，并可同时启用多个（OIDC、LDAP、SAML、本地、GitHub/GitLab OAuth）。需要决定：平台是自己实现各协议，还是依赖一个外置身份代理（如 Dex、Keycloak），以及"多身份映射到一个用户"的模型放在哪里。

## 决策驱动因素

1. 零代码接入新 IdP（G-002）。
2. 气隙部署与最小依赖（G-011、C-005）：强制依赖 Keycloak 会显著增加运维负担。
3. 同一人多身份的关联（FR-IAM-003）必须在平台内，因为 Team 成员、审计都以平台 User 为主体。
4. 企业已有 Keycloak/Dex/Okta 时，应能直接作为上游 OIDC 接入，而非再做一层。

## 备选方案

### 方案 A：强制依赖外置身份代理（Dex 或 Keycloak），平台只做 OIDC 客户端（Gitpod 早期 + Coder 的部分做法）

- 优点：协议实现外包；LDAP/SAML 一步到位。
- 缺点：多一个必须部署的有状态组件；用户身份关联、组映射仍需平台实现；Dex 本身对本地账号/用户管理支持弱；对小团队过重。

### 方案 B（选定）：平台内置 Identity Broker，定义 `identity.provider.v1` 插件接口；OIDC 与 local 为内置实现；LDAP、SAML、GitHub、GitLab 作为内置或外部插件；Keycloak/Dex/Okta 作为上游 OIDC 直接接入

- 优点：最小依赖；多 IdP 并存与身份关联在一个模型内；OIDC 覆盖绝大多数企业；SAML/LDAP 以插件形式按需启用。
- 缺点：需要自己维护 OIDC 客户端实现（成熟库可用）与 local 账号安全（Argon2id、锁定、MFA 延后）；SAML 实现复杂度高（放 P1 并可借助成熟库）。

### 方案 C：仅支持 OIDC，其他协议要求用户自行用 Dex 桥接

- 优点：平台最简。
- 缺点：违背用户"可插拔 LDAP/SAML/本地账号"的明确要求；LDAP 直连在企业内网非常常见。

## 决策

采用 **方案 B**。接口核心（详见 identity/interfaces.md）：

```
IdentityProvider
  Describe() → {type, displayName, capabilities{redirectFlow, credentialFlow, groupClaims, logout}}
  BeginAuth(ctx, {providerId, callbackUrl, state}) → {redirectUrl} | {formSchema}   // 重定向流（OIDC/SAML/OAuth）或凭据流（LDAP/local）
  CompleteAuth(ctx, {state, callbackParams | credentials}) → ExternalIdentity{subject, email, emailVerified, displayName, avatarUrl, groups[], rawClaims, amr[]}
  ValidateConfig(config) → errors[]
  Health() → status
```

Identity Broker（iam 模块）负责：state/nonce/PKCE、`ExternalIdentity → Identity/User` 映射（含 `linkByEmail`、`allowSignup`、域白名单）、组映射（FR-IAM-009）、会话签发。插件不接触 User/Session 表。

## 后果

- 正面：满足多 IdP 并存、零代码接入；企业已有 IdP 直接用 OIDC；local 保证无外部依赖可用。
- 负面：平台承担认证安全面；需要安全评审与渗透测试（NFR-SEC-007）；SAML 实现工作量大（P1）。
- ~~SCIM 用户供应（OQ-011）不在本 ADR，留 P2。~~ **superseded by ADR-0013**：不提供 SCIM；组映射与停用改由平台从 IdP 单向同步（登录时 + 可选周期目录同步）。
