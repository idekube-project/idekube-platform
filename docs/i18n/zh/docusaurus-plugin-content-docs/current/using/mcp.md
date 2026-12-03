---
title: AI 智能体（MCP）
---

支持[模型上下文协议](https://modelcontextprotocol.io)（Model Context Protocol）的 AI 智能体或编辑器可以你的身份在平台上工作：查找模板，创建、更改、启动、停止和删除工作空间、存储卷与集群，设置变量，读写运行中工作空间的文件，以及检查和保存模板草稿。平台提供两种服务方式。

## 从平台访问 {#from-the-platform}

平台通过 `/v1/mcp` 上的 Streamable HTTP 提供 MCP，例如 `https://idekube.example.org/v1/mcp`。请向智能体提供该地址，并在请求头 `Authorization: Bearer idk_…` 中提供一个 [API 令牌](account.md#api-tokens)。

智能体只会获得其令牌允许的工具。**只读**令牌会获得读取工具，但不能获得变量或工作空间文件的工具；与 API 一样，这些工具需要**读写**权限。令牌的[权限](../administration/users-and-roles.md)还会提供各自的管理工具：`worker:read` 对应 `admin_inspect_workers`；`worker:read`、`workspace:read` 或 `storage:read` 对应 `admin_inspect_usage`；`job:read` 对应 `admin_inspect_jobs`；`audit:read` 对应 `admin_query_audit`。平台管理员可以只提供读取工具、不提供文件或管理工具，或关闭端点；关闭后端点会返回 `mcp_disabled`。请参阅 [`mcp` 设置](../administration/settings.md#mcp)。

## 在你的机器上运行 {#on-your-machine}

`idkctl mcp serve` 会在你的机器上通过标准输入和输出运行同一服务器，并使用你通过 [`idkctl` 命令行](cli.md)登录的上下文。请将智能体配置为以命令形式启动它。

- 它会增加 `workspace_exec`，通过 SSH 在运行中的工作空间内执行命令，并像 [`idkctl port-forward`](cli.md#ssh) 一样使用你的密钥登录。
- `--read-only` 只提供读取工具，不包括 `workspace_exec`；`--no-exec` 仅排除 `workspace_exec`。
- `--workspace <name>` 指定智能体未指明工作空间时，工具所操作的工作空间。

平台的 `mcp` 设置不会作用于它：它可以执行其令牌允许的操作。

## 提供的内容 {#what-it-offers}

| 类型 | 名称 |
|---|---|
| 读取工具 | `get_current_user`、`inspect_teams`、`list_locations`、`list_templates`、`check_template`、`list_workspaces`、`get_workspace`、`list_volumes`、`list_clusters`、`list_variables`、`workspace_list_files`、`workspace_read_file`、`workspace_get_tasks` |
| 更改工具 | `create_workspace`、`update_workspace`、`set_workspace_power`、`delete_workspace`、`manage_volume`、`manage_cluster`、`set_variable`、`save_template_draft`、`workspace_write_file`、`workspace_delete_file` |
| 资源 | `idekube://me`、`idekube://teams`、`idekube://locations`、`idekube://workspaces/{workspace}`、`idekube://templates`、`idekube://template-language` |
| 提示词 | `launch-dev-environment`、`diagnose-workspace`、`author-idekube-template`，以及面向 `worker:read` 或 `job:read` 权限持有者的 `platform-health-triage` |
