# 评审报告目录

| 项目 | 值 |
|---|---|
| 标题 | PRD 评审报告目录说明 |
| 状态 | Stable |
| 版本 | 0.2.0 |
| 最后更新 | 2026-10-10 |
| 上游依赖 | [../README.md](../README.md) |

## 用途

本目录存放对 `docs/prd/` 文档体系的独立评审报告。评审报告由**审查者**写入，作者（设计负责人）不修改报告正文，只在报告末尾追加回应。

## 审查者与范围

| 审查者 | 发现 ID 前缀 | 主审范围 |
|---|---|---|
| product-reviewer | `PR-xxx` | 00-vision、01-requirements、05-verification（验收）、06-execution（里程碑） |
| principal-architect | `ARCH-xxx` | 02-domain、03-architecture、04-subsystems |
| reliability-engineer | `REL-xxx` | 状态机、不变量、数据流、失败场景、可靠性类 NFR |

## 命名规则

```
<YYYY-MM-DD>-<product|architecture|reliability>-<scope>.md
```

示例：`2026-10-11-architecture-full.md`、`2026-10-12-reliability-workspace-lifecycle.md`。

## 报告格式建议

```markdown
# <审查类型> 评审：<scope>
- 评审对象版本: <README 状态表中的版本>
- 评审日期:
- 审查者:

## 发现
| ID | 严重度 (BLOCKER/HIGH/MEDIUM/LOW) | 位置 (文件#章节 / 需求 ID) | 描述 | 建议 |
|---|---|---|---|---|

## 总结与结论
```

## 作者回应

作者在报告末尾追加：

```markdown
## Author Response (Round N)
| 发现 ID | 处理 (accepted / rejected / deferred) | 变更摘要 | 影响的文档/ID |
|---|---|---|---|
```

每轮回应后，作者更新 `../README.md` 的文档状态表（版本 +0.0.1 或 +0.1.0）与 Open Questions 表。

## 严重度定义

| 级别 | 含义 |
|---|---|
| BLOCKER | 不解决则设计不可实现或存在正确性/安全缺陷；阻止进入下一阶段 |
| HIGH | 重大缺口或矛盾，需在本轮修订 |
| MEDIUM | 应修订，但可在下一里程碑处理 |
| LOW | 建议/文风/可读性 |
