# ADR-0021：控制台源与工作空间入口不重叠

| 项目 | 值 |
|---|---|
| 状态 | proposed（0.3.8 新增） |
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
| **X3（选定）校验不重叠 + host-only `__Host-` cookie + Gateway 剥离平台 cookie 与凭据头** | 写入与启动两处校验；cookie 只属于控制台主机且不能被子域覆盖；即使配置出错，转发给工作空间的请求中也没有平台凭据 | 三层互相独立，任一层失效时另外两层仍成立；成本是几项校验与一条转发规则 |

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
