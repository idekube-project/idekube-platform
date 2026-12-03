---
title: Canvas 快速开始
---

使用 [Canvas 插件](canvas.md) 的最简流程：管理员允许该工具一次，之后每位教师各连接一次。

## Canvas 管理员允许该工具 {#a-canvas-administrator-allows-the-tool}

1. 在 IDEKube 的 **Canvas** 页面，选择 **注册到学习平台** 并复制链接。链接在一小时内有效，只能使用一次。

   ![注册链接](img/canvas-register-link.png)

2. 在 Canvas 中，前往 **管理员 → 开发者密钥 → + 开发者密钥 → LTI 注册**，粘贴链接并选择 **继续**。

   ![在 Canvas 中粘贴链接](img/canvas-paste-link.png)

3. 检查 IDEKube 请求的内容，然后选择 **启用并关闭**。

   ![检查注册信息](img/canvas-review.png)

4. 前往 **管理员 → 应用 → 管理 → IDEKube → 修改可用性**，选择 **可用** 并保存。在此之前，Canvas 会向所有课程隐藏新注册的工具。

   ![使工具可用](img/canvas-availability.png)

若要让教师为活动添加课程文件，还需按照[课程文件](canvas.md#course-files)中的说明添加 API 开发者密钥。

## 教师连接到 IDEKube {#a-teacher-connects-to-idekube}

1. 在课程的 **模块** 中，添加一个条目，选择 **外部工具 → IDEKube**，然后选择 **连接 IDEKube 账户**。

   ![从工具发起连接](img/canvas-teacher-connect-button.png)

2. 在打开的窗口中，使用自己的账号登录 IDEKube，然后选择 **连接并继续**。Canvas 绝不会将你自动登录到 IDEKube：连接只是告诉 IDEKube 你在 Canvas 中的身份。你可以在 **个人资料 → Canvas** 下移除连接。

   ![连接账号](img/canvas-teacher-connect.png)

3. 返回 Canvas，选择模板和课程文件；如果学生应共享某个团队的配额，还要选择你的一个共享团队作为 **课程绑定团队**。选择 **添加到课程**，然后选择 **添加条目**。学生第一次打开活动时连接自己的账号，并选择其工作空间所属的[团队](canvas.md#course-teams-and-quotas)。

   ![放置活动](img/canvas-teacher-place.png)
