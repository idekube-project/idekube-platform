# ADR-0021：控制台源与工作空间入口不重叠

| 项目 | 值 |
|---|---|
| 状态 | accepted（所有者 2026-10-18 批准，0.6.6）；原 proposed（0.3.8 新增）；0.3.9 补充：同源情形的防线更正、主机名规范化、server 只在控制台主机上接受会话 cookie、按主机分流、`Authorization` 剥离的识别规则；0.4.0 补充：请求主机的取值来源与可信代理；**0.7.2 补充**：可信代理只采用 `auth.trustedProxyHeader` 声明的一族转发头（所有者 2026-10-31 批准） |
| 日期 | 2026-10-17 |
| 关联需求 | NFR-SEC-009, FR-NET-002, FR-NET-003, FR-NET-011, INV-IAM-008, C-007 |
| 补充 | [ADR-0005](ADR-0005-workspace-network-access.md)（控制台会话与工作空间访问 cookie 分离）；[ADR-0011](ADR-0011-gateway-shards.md) 决策 6（URL 与 DNS）。本 ADR 不属于 Gateway 整体重审（OQ-054）的范围：它约束的是控制台与工作空间之间，而工作空间之间的浏览器隔离仍随 OQ-054 第 5 项（FR-NET-013） |
| 上游 | 评审发现 REL-049（HIGH，`reviews/2026-10-17-reliability-v0.3.7.md`）；用户 2026-10-17 指示"其他的统一按照建议进行修改" |

## 背景

NFR-SEC-009 承诺"控制台会话 cookie 永不发送到工作空间域"。这一承诺依赖部署配置：没有任何校验阻止 Shard 的 `pathHost` 等于控制台主机，或控制台主机落入某个 Shard 的 `*.<workspaceDomain>`。path 路由是没有通配 DNS 时的规定回退（C-007、FR-NET-002），单主机安装（compose、`all-in-one`）恰恰最可能把两者配成同一主机。一旦重叠，工作空间中运行的代码（仓库代码、team 端口上的应用）与控制台同源，可以以访问者的控制台会话行事；访问者为平台管理员时，等价于平台管理员。另外，identity spec 的会话 cookie 配置写有 `domain: console.example.com`，设置 `Domain` 属性会使 cookie 发往该主机的所有子域；Gateway 也没有写明转发前剥离平台 cookie 与凭据头。

## 决策驱动因素

1. 控制台会话是平台中权限最大的浏览器凭据，它的边界不能依赖未校验的配置。
2. 所有受支持的部署形态（Helm、compose、`all-in-one`）都不能进入控制台与工作空间同源的状态。
3. 不改变 Gateway 的整体设计（OQ-054 推迟），只增加配置校验与转发时的剥离规则。
4. 不新增外部依赖。

## 备选方案

| 方案 | 说明 | 评估 |
|---|---|---|
| X1 只在文档中要求运维不要重叠 | 依赖人工 | 单主机安装最容易出错；不满足驱动因素 2；否决 |
| X2 要求控制台与工作空间使用不同的可注册域 | 最强的隔离（不同站点） | 小团队与气隙环境往往只有一个域名，门槛过高；作为推荐写入安装文档，不作为强制 |
| **X3（选定）校验不重叠 + host-only `__Host-` cookie + Gateway 剥离平台 cookie 与凭据头** | 写入与启动两处校验；cookie 只属于控制台主机且不能被子域覆盖；即使配置出错，转发给工作空间的请求中也没有平台凭据 | ~~三层互相独立，任一层失效时另外两层仍成立；~~（0.3.9 勘误：该论断对同源情形不成立，见补充 0.3.9 §1）成本是几项校验与一条转发规则 |

## 决策

1. **不重叠规则**：控制台主机（server 配置 `auth.consoleUrl` 的主机部分）不得等于任何非 `DECOMMISSIONED` Shard 的 `pathHost`，也不得等于任何 Shard 的 `workspaceDomain` 或以 `.<workspaceDomain>` 结尾。
2. **校验位置**：
   - runtime 的 `CreateCluster`（`default` Shard）、`CreateShard` 与修改入口字段的 `UpdateShard` 在事务中校验，违反即 `INVALID_ARGUMENT/SHARD_HOST_CONFLICTS_CONSOLE`；
   - server 启动时读取全部非 `DECOMMISSIONED` Shard 校验，违反即启动失败并输出冲突的 Shard 与主机（覆盖"先建 Shard、后改控制台地址"的顺序）；
   - Gateway 启动时以 `GetShardConfig` 返回的本 Shard 入口与 server 的控制台地址（同一响应返回）校验，违反即启动失败；Gateway 本地配置的 `consoleUrl` 与 server 返回值不一致时同样启动失败；
   - `idekube-platform admin preflight` 增加同一检查（只是提前发现，不是保证）。
3. **控制台会话 cookie**：会话与 refresh cookie 为 host-only（不设 `Domain` 属性），名称带 `__Host-` 前缀（`__Host-idk_session`、`__Host-idk_refresh`），`Secure`、`Path=/`、`HttpOnly`、`SameSite=Lax`。`__Host-` 前缀使子域无法设置或覆盖这些 cookie。identity spec 删除 `auth.cookie.domain` 配置项。
4. **Gateway 转发前剥离**：Gateway 在把请求转发到工作空间之前，从 `Cookie` 头中删除平台 cookie（`__Host-idk_session`、`__Host-idk_refresh` 与工作空间访问 cookie `idk_ws`），并删除携带平台凭据（PAT 或工作空间访问 token）的 `Authorization` 头；Gateway 已在认证阶段消费这些凭据，工作空间中的代码不需要也不应看到它们。
5. **推荐**：安装文档推荐把控制台放在与工作空间域不同的可注册域（X2），但不强制。

## 后果

- 正面：NFR-SEC-009 的承诺有了可执行的前提（INV-IAM-008）；配置出错时在写入或启动阶段失败，而不是在运行时静默暴露控制台会话；访问者的 PAT 与工作空间 token 不再随请求到达被访问的工作空间（team 端口场景）。
- 负面：server 与 Gateway 的启动依赖额外校验，修改控制台地址前须确认不与现有 Shard 冲突；剥离 `Authorization` 头后，工作空间内的应用不能复用平台凭据做认证（这本来就不是受支持的用法）。
- 不解决：工作空间之间的浏览器隔离（同一 `workspaceDomain` 下的工作空间仍同站点，path 模式下仍同源），仍是 FR-NET-013 与 OQ-054 第 5 项的范围。

需同步的工件：NFR-SEC-009、FR-NET-003、INV-IAM-008（新）、domain-model（Shard）、runtime spec §5.4 与 interfaces §4（错误码 `SHARD_HOST_CONFLICTS_CONSOLE`）、gateway spec §5.3/§5.8/§6、gateway interfaces（`GetShardConfig` 返回控制台地址）、identity spec §6（cookie）、data-flow §1/§3、UC-003、AC-NET-014（新）、FS-052（新）、implementation-plan T-NET-14（新）、T-IAM-05、T-RT-02、traceability。

## 补充（0.3.9）：同源情形、主机名规范化、会话 cookie 的主机约束与剥离规则

上游：用户 2026-10-18 裁决（保留 path 模式；"path 模式下工作空间与控制台不可用同一个主机名"即可，本轮只做直接修正，不新增单机默认主机名等产品决策，删除"三层互相独立"等过度表述）；评审发现 REL-058、ARCH-070（`reviews/2026-10-18-*-v0.3.8.md`）。本补充只追加；与上文冲突之处以本补充为准。

1. **更正：不重叠规则是同源情形的根本防线**（取代 X3 评估与"后果"中"三层互相独立、任一层失效时另外两层仍成立"的论断，原文以删除线保留）：一旦控制台主机与某个工作空间入口相同（同源），host-only cookie 会随发往该主机的请求发送，Gateway 的剥离只作用于转发给工作空间的请求，挡不住工作空间页面在浏览器内对控制台 API 的同源调用。因此同源情形只由决策 1 的不重叠规则防护；决策 3、4 在不同源但同站点等情形下提供额外保护。
2. **规范化比较**（ARCH-070 (1)(2)、REL-058 (b)）：比较前把控制台主机与 Shard 入口主机都规范化——转小写、去掉末尾的点、IDN 转为 A-label、去掉端口（cookie 不区分端口），IP 字面量按地址比较；`pathHost` 与 `workspaceDomain` 一律与**全部非 `DECOMMISSIONED`** 的 Shard 比较（取代决策 1 中 `workspaceDomain` 与"任何 Shard"比较的写法）。写入时校验（`CreateCluster`、`CreateShard`、`UpdateShardEntry`——0.3.9 起入口字段经独立 RPC 修改，ADR-0017 补充 0.3.9）、server 与 Gateway 启动时校验以及 `admin preflight` 共用同一实现。
3. **会话 cookie 的主机约束**（REL-058 (c)）：server 只在 `auth.consoleUrl` 的主机（规范化后比较）上签发与接受会话与 refresh cookie；以其他主机名到达的请求不签发 cookie，带会话 cookie 也不认（控制台页面重定向到 `auth.consoleUrl`，API 返回 401）。`all-in-one` 与 compose 在单一监听上按请求主机精确分流：`auth.consoleUrl` 的主机进入控制台、`/api` 与 `/auth/*`，Shard 入口主机进入 Gateway，未知主机返回 404，不落到控制台。
4. **`Authorization` 头的剥离规则**（ARCH-070 (3)、REL-058 (d)）：Gateway 转发前删除 (a) 它在本请求中用于认证的那个凭据头，以及 (b) 任何值为平台 PAT（前缀 `idk_pat_`）或由平台签名密钥签发（`iss` 等于平台 issuer）的 Bearer token 的 `Authorization` 头；其余 `Authorization` 头（如 team 端口上应用自己的 Basic 认证）原样转发。
5. **不在本轮处理**：单机形态的默认主机名方案（ARCH-070 (4)）按用户裁决不作新的产品决策；Gateway 本地 `consoleUrl` 与 `ShardConfig.console_url` 的重复（ARCH-070 (5)）保留现状，留待 Gateway 整体重审（OQ-054）一并评估。

需同步的工件：NFR-SEC-009、INV-IAM-008、identity spec §5/§6、gateway spec §5.3/§5.8 与 interfaces、runtime spec §5.4 与 interfaces §4、architecture §3、system-context §4、data-flow §1/§3、AC-NET-014、FS-052、implementation-plan T-IAM-05、T-NET-14。

## 补充（0.4.0）：请求主机的取值来源与可信代理

上游：评审发现 REL-072（LOW，`reviews/2026-10-19-reliability-v0.3.9.md`）。本补充只追加。

1. **默认只认 `Host`**：server 判定"请求是否到达控制台主机"（0.3.9 补充第 3 条）与 `all-in-one` 按主机分流时，默认只采用 HTTP/1.1 的 `Host` 头或 HTTP/2 的 `:authority`，不采用 `X-Forwarded-Host`/`Forwarded`。
2. **可信代理**：只有连接来自配置的可信代理来源（`auth.trustedProxies`，Gateway 为 `gateway.trustedProxies`，CIDR 列表，默认为空）时才采用转发主机头；来自其他来源的转发主机头被忽略并计数。部署在会改写 `Host` 的 Ingress 之后时，按安装文档把 Ingress 的来源配置为可信代理。
3. **可见性**：server 与 Gateway 启动日志、`admin preflight` 输出实际判定所用的控制台主机与可信代理配置；Helm 与 compose 的默认值与之对齐（默认不信任转发头）。

需同步的工件：identity spec §6、gateway spec §6、architecture §3、AC-NET-014、FS-052。

## 补充（0.7.2）：可信代理只采用一族转发头（`auth.trustedProxyHeader`）

上游：MS-00 代码审查与所有者 2026-10-31 批准的新配置键（变更请求 0.7.2 A10，修复任务 F2 已实现）。本补充只追加，细化补充 0.4.0 第 2 条。

1. **问题**：MS-00 的实现对可信代理来源的请求总是优先采用 `Forwarded`、其次 `X-Forwarded-*`。常见代理（nginx-ingress、ALB、Envoy）只追加 `X-Forwarded-For`，会把客户端自带的 `Forwarded` 原样转发，客户端因此能伪造审计的 `actor.ip` 与判定控制台主机所用的请求主机；反过来的优先顺序有对称的漏洞。
2. **决策**（所有者 2026-10-31 批准）：新增配置键 `auth.trustedProxyHeader`，取值 `x-forwarded`（默认，`X-Forwarded-Host` 与 `X-Forwarded-For`）或 `forwarded`（`Forwarded`），环境变量 `IDEKUBE_AUTH_TRUSTED_PROXY_HEADER`。来自 `auth.trustedProxies` 来源的请求只读取所声明的那一族决定请求主机与客户端地址，另一族完全忽略——即使格式错误也不报错、不回退；来自其他来源的请求两族都忽略（补充 0.4.0 第 2 条不变）。
3. **Gateway**（作者按同一规则写明，不新增配置键）：Gateway（Envoy）对 `gateway.trustedProxies` 来源只采用 `X-Forwarded-*` 一族（Envoy 的 XFF 处理），`Forwarded` 从不用于判定请求主机与客户端地址；在只写 `Forwarded` 的代理之后部署 Gateway 不受支持，安装文档写明。
4. 可见性：启动日志与 `admin preflight` 同时输出 `trustedProxyHeader`（补充 0.4.0 第 3 条）。

需同步的工件：identity spec §6、architecture §9.1、gateway spec §5.3 与 §6、NFR-SEC-001、NFR-SEC-009 (2)、AC-NET-014 (9)、traceability。
