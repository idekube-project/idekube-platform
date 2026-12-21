---
title: 备份
---

平台会将其数据库备份到[对象存储](storage.md#object-storage)：所有数据表取自同一个快照，以保持一致，使用 zstd 压缩，存放在 `backups/<time>-<id>.idekube.zst` 下。管理界面的**备份**页面（需要管理员拥有的 `backup:manage` 权限）会列出备份、预览即将执行的计划、立即创建备份，并通过有效期为 15 分钟的签名链接下载备份。

:::caution 备份能够提供保护之前的前提条件
- **先配置 `object_storage`：**尽管 `backup.schedule_preset` 默认为 `daily`，**但在配置[对象存储](storage.md#object-storage)之前，计划备份和手动备份都不会运行**。
- **从第一天起在外部备份 `IDEKUBE_SECRET_KEY`：**密钥（`secretKey`，使用 `openssl rand -base64 36` 生成，或存储在发布 Secret 的 `secret-key` 键中）**不在**数据库备份中。没有它（以及所有有效的 `previousSecretKeys`），备份中密封的凭据、两步验证种子和工作节点 mTLS CA 都将无法打开。
- **加密并严格限制对备份 S3 存储桶的访问：**运行时设置（包括 SMTP 密码、OIDC 客户端密钥、Webhook 密钥和 S3 密钥）存储在备份归档内的 `settings` 表中。启用服务器端加密（SSE-S3 或 SSE-KMS）、阻止公开访问，并添加 S3 生命周期规则以中止未完成的分段上传。
:::

如果使用外部或托管的 PostgreSQL 服务，也可以在内置快照之外或改为使用 PostgreSQL 原生的 `pg_dump` 或时间点恢复（PITR）。

## 计划和保留策略 {#schedule-and-retention}

备份使用 Proxmox 风格的日历计划和 `prune-backups` 保留策略，在 `backup` 设置分区中配置：

| `backup.` | 默认值 | 含义 |
|---|---|---|
| `schedule_preset` | `daily` | `off`、`hourly`、`daily`、`weekly`、`monthly` 或 `custom`。每分钟运行的 `backup.take` 任务会检查计划时段是否到期，不会重复触发，也不会在停机后补跑错过的时段。临时手动备份不会阻止计划备份运行。 |
| `schedule` | `""` | 当 `schedule_preset` 为 `custom` 时使用。接受 Proxmox / systemd `OnCalendar` 表达式，例如 `02:00`、`*:0/15`、`mon..fri 03:30`、`sat 04:00`、`*-*-01 00:00`，或简写（`minutely`、`hourly`、`daily`、`weekly`、`monthly`、`yearly`、`quarterly`、`semiannually`）。 |
| `timezone` | `UTC` | 同时用于计划计算和保留时间桶的 IANA 时区（例如 `UTC`、`Asia/Shanghai`、`Europe/Paris`）。 |
| `retention.keep_last` | `0` | 始终保留最新数量的备份。 |
| `retention.keep_hourly` | `0` | 在包含备份的不同小时中，为此数量的小时各保留最新一份剩余备份。 |
| `retention.keep_daily` | `7` | 在包含备份的不同日期中，为此数量的日期各保留最新一份剩余备份。 |
| `retention.keep_weekly` | `0` | 在包含备份的不同 ISO 周（周一开始）中，为此数量的周各保留最新一份剩余备份。 |
| `retention.keep_monthly` | `0` | 在包含备份的不同自然月中，为此数量的月各保留最新一份剩余备份。 |
| `retention.keep_yearly` | `0` | 在包含备份的不同自然年中，为此数量的年各保留最新一份剩余备份。 |

保留层级按最新优先，以严格的 Proxmox 顺序计算（`keep_last` → `keep_hourly` → `keep_daily` → `keep_weekly` → `keep_monthly` → `keep_yearly`）。已被较早层级保留的备份会将其时间桶标记为已覆盖，供较粗层级判断；没有备份的时间段不占用名额。将六个保留字段全部设为 `0` 会保留所有备份。

备份在平台运行时创建，使用不会阻塞任何人的只读事务。同一时间只创建一个备份；如果副本在创建过程中停止运行，备份会继续运行，并在六小时后标记为失败。

备份包含平台保存在数据库中的所有内容：带有密码哈希的账号、团队、模板、工作空间、存储卷、账本、审计日志、运行时更改的设置，以及使用密钥密封的内容，例如 Git 账号令牌。存储桶应与数据库一样严格保密。备份不包含对象存储中已有的内容（课程文件和存储卷归档），也不包含部署自身的设置文件和 Secret。

## 恢复 {#restoring}

恢复时，系统会结束快照中仍在运行的备份任务。自动清理只会删除明确标记为失败或已清理的遗留对象。数据库中没有记录的较新备份会保留，请在对象存储中单独管理。

`idekube restore <backup>` 会用备份替换数据库中的内容：备份来源可以是对象存储中某个备份的名称、一个文件，或表示标准输入的 `-`。它首先将数据库模式更新到最新，并拒绝模式与当前发布版本不同的备份：请使用创建该备份的发布版本恢复，然后再升级。整个恢复过程在一个事务中完成，因此恢复失败时数据库保持原样。数据表填满后才恢复外键，从而检查其中的内容。

要恢复一个安装环境：

1. 安装相同的发布版本，使用相同的 `secretKey`（以及 `previousSecretKeys`），以便再次打开备份中密封的内容；如果从对象存储读取备份，还要在其部署设置中配置 `object_storage`。
2. 将 API 服务器缩容到零，确保恢复期间没有内容写入 PostgreSQL：

   ```shell
   kubectl -n idekube scale statefulset/idekube-apiserver --replicas=0
   ```

3. 在一次性的 Kubernetes `Job` 中运行 `idekube restore`，复用发布版本的镜像、Secret（`idekube`）和设置 ConfigMap（`idekube-settings`）。Pod 模板带有专用的 `app.kubernetes.io/component: restore` 选择器标签（并将 `app.kubernetes.io/instance` 与 Helm 发布名匹配），因此捆绑的 PostgreSQL 和 Valkey `NetworkPolicy` 资源会允许该 Job 连接：

   ```yaml
   apiVersion: batch/v1
   kind: Job
   metadata:
     name: idekube-restore
     namespace: idekube
   spec:
     backoffLimit: 0
     template:
       metadata:
         labels:
           app.kubernetes.io/name: idekube-platform
           app.kubernetes.io/instance: idekube
           app.kubernetes.io/component: restore
       spec:
         restartPolicy: Never
         serviceAccountName: idekube-apiserver
         automountServiceAccountToken: false
         securityContext:
           runAsNonRoot: true
           runAsUser: 10001
           seccompProfile:
             type: RuntimeDefault
         containers:
           - name: restore
             image: ghcr.io/idekube-project/idekube-platform-apiserver:<version>
             args: ["restore", "backups/20261123T040000Z-42.idekube.zst"]
             env:
               - name: IDEKUBE_DATABASE_URL
                 valueFrom: {secretKeyRef: {name: idekube, key: database-url}}
               - name: IDEKUBE_VALKEY_URL
                 valueFrom: {secretKeyRef: {name: idekube, key: valkey-url}}
               - name: IDEKUBE_SECRET_KEY
                 valueFrom: {secretKeyRef: {name: idekube, key: secret-key}}
               - name: IDEKUBE_PREVIOUS_SECRET_KEYS
                 valueFrom: {secretKeyRef: {name: idekube, key: previous-secret-keys}}
               - name: IDEKUBE_SETTINGS_FILE
                 value: /etc/idekube/settings.yaml
             securityContext:
               allowPrivilegeEscalation: false
               readOnlyRootFilesystem: true
               capabilities: {drop: ["ALL"]}
             volumeMounts:
               - name: settings
                 mountPath: /etc/idekube
                 readOnly: true
         volumes:
           - name: settings
             configMap:
               name: idekube-settings
   ```

   观察 Job 直到完成（`kubectl -n idekube logs -f job/idekube-restore`），然后删除该 Job。

4. 清空 Valkey，清除备份时间点之后产生的旧会话、刷新令牌和缓冲的活跃时间戳（对于捆绑的 Valkey，使用发布 Secret 的 `valkey-password` 键中的密码，在 `idekube-valkey-0` 内运行 `valkey-cli FLUSHDB`；对于外部 Valkey，清空其数据库）。
5. 将 API 服务器恢复为正常副本数：

   ```shell
   kubectl -n idekube scale statefulset/idekube-apiserver --replicas=2
   ```

6. **检查并恢复工作节点。**恢复期间工作节点会继续运行。当其 Agent 重新连接并检测到数据库纪元回退时，会自动进入**维护中**安全保持状态，以免备份之后创建的工作空间和存储卷被停止或删除。打开**工作节点**页面，核实每个工作节点的状态；准备好继续协调后，点击**恢复**（恢复为**启用**或**已封锁**）；请参阅[维护](workers.md#maintenance)。

### 使用 Docker Compose {#with-docker-compose}

在 [Docker Compose](../getting-started/install-docker.md) 安装中，用相同的 `IDEKUBE_SECRET_KEY`（以及 `IDEKUBE_PREVIOUS_SECRET_KEYS`）启动同一发布版本，从**备份**页面下载备份，然后在 `compose.yaml` 所在目录中执行第 2 到第 5 步：

```shell
docker compose stop apiserver
docker compose run --rm --no-deps -T apiserver restore - < <backup>.idekube.zst
docker compose exec valkey valkey-cli FLUSHDB
docker compose start apiserver
```

然后按第 6 步检查并恢复工作节点。
