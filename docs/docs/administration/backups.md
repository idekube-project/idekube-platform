---
title: Backups
---

The platform backs up its database to the [object store](storage.md#object-storage): every table, taken in one snapshot so that they agree, compressed with zstd, under `backups/<time>-<id>.idekube.zst`. The **Backups** page of the administration (`backup:manage`, which admins hold) lists them, previews upcoming scheduled runs, takes one now and downloads one through a link signed for a quarter of an hour.

:::caution Prerequisites before backups protect you
- **Configure `object_storage` first:** even though `backup.schedule_preset` defaults to `daily`, **no scheduled or manual backups run until [object storage](storage.md#object-storage) is configured**.
- **Back up `IDEKUBE_SECRET_KEY` externally on Day 1:** the secret key (`secretKey`, generated with `openssl rand -base64 36` or stored in the release Secret's `secret-key` key) is **not** inside database backups. Without it (and any active `previousSecretKeys`), sealed credentials, 2FA seeds and worker mTLS CAs in the backup cannot be opened.
- **Encrypt and lock down the backup S3 bucket:** runtime settings (including SMTP passwords, OIDC client secrets, webhook secrets and S3 keys) are stored in the `settings` table inside the backup archive. Enable server-side encryption (SSE-S3 or SSE-KMS), block public access, and add an S3 lifecycle rule to abort incomplete multipart uploads.
:::

If you run an external or managed PostgreSQL service, you can also use PostgreSQL's native `pg_dump` or Point-in-Time Recovery (PITR) alongside or instead of built-in snapshots.

## Schedule and retention

Backups use Proxmox-style calendar schedules and `prune-backups` retention policies configured in the `backup` settings section:

| `backup.` | Default | Meaning |
|---|---|---|
| `schedule_preset` | `daily` | `off`, `hourly`, `daily`, `weekly`, `monthly`, or `custom`. The per-minute job `backup.take` checks whether a scheduled slot is due without double-firing or backfilling missed slots after downtime. Ad-hoc manual backups do not suppress scheduled runs. |
| `schedule` | `""` | Used when `schedule_preset` is `custom`. Accepts Proxmox / systemd `OnCalendar` expressions such as `02:00`, `*:0/15`, `mon..fri 03:30`, `sat 04:00`, `*-*-01 00:00`, or shorthands (`minutely`, `hourly`, `daily`, `weekly`, `monthly`, `yearly`, `quarterly`, `semiannually`). |
| `timezone` | `UTC` | IANA time zone (e.g. `UTC`, `Asia/Shanghai`, `Europe/Paris`) applied to both schedule evaluation and retention time buckets. |
| `retention.keep_last` | `0` | Always keep this many of the latest backups. |
| `retention.keep_hourly` | `0` | Keep the newest remaining backup for this many distinct hours that contain backups. |
| `retention.keep_daily` | `7` | Keep the newest remaining backup for this many distinct days that contain backups. |
| `retention.keep_weekly` | `0` | Keep the newest remaining backup for this many distinct ISO weeks (Monday start) that contain backups. |
| `retention.keep_monthly` | `0` | Keep the newest remaining backup for this many distinct calendar months that contain backups. |
| `retention.keep_yearly` | `0` | Keep the newest remaining backup for this many distinct calendar years that contain backups. |

Retention tiers are evaluated newest-first in strict Proxmox order (`keep_last` → `keep_hourly` → `keep_daily` → `keep_weekly` → `keep_monthly` → `keep_yearly`). Backups already kept by an earlier tier mark their bucket as covered for coarser tiers, and time periods without backups do not consume quota. Setting all six retention fields to `0` keeps every backup.

A backup is taken while the platform runs, in a read-only transaction that blocks nobody. One is taken at a time; a replica that dies while taking one leaves it running, and it is marked failed after six hours.

What a backup holds is all the platform keeps in its database: accounts with their password hashes, teams, templates, workspaces, volumes, the ledger, the audit log, the settings changed at runtime, and what it sealed with its secret key, such as tokens of Git accounts. Keep the bucket as private as the database. It does not hold what the object store keeps already, course files and archives of volumes, nor the deployment's own settings file and secrets.

## Restoring

Restore closes backup runs still marked as running in the snapshot. Cleanup removes leftover objects only for known failed or pruned runs. Manage newer objects absent from the restored database directly in the object store.

`idekube restore <backup>` replaces what a database holds with a backup: the name of one in the object store, a file, or `-` for standard input. It brings the schema up to date first and refuses a backup taken of another schema than the release's: restore with the release that took the backup, then upgrade. The whole restore is one transaction, so a restore that fails leaves the database as it was. Foreign keys are put back once the tables are filled, which checks what they hold.

To recover an installation:

1. Install the same release, with the same `secretKey` (and `previousSecretKeys`), so that what the backup sealed opens again, and with `object_storage` in its deployment settings if the backup is read from the object store.
2. Scale the API servers to zero so nothing writes to PostgreSQL during the restore:

   ```shell
   kubectl -n idekube scale statefulset/idekube-apiserver --replicas=0
   ```

3. Run `idekube restore` in a one-off Kubernetes `Job` reusing the release's image, Secret (`idekube`) and settings ConfigMap (`idekube-settings`). The Pod template carries the dedicated `app.kubernetes.io/component: restore` selector labels (matching `app.kubernetes.io/instance` to your Helm release name) so the bundled PostgreSQL and Valkey `NetworkPolicy` resources permit the Job to connect:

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

   Watch the Job until it completes (`kubectl -n idekube logs -f job/idekube-restore`), then delete the Job.

4. Flush Valkey so stale sessions, refresh tokens and buffered activity timestamps from after the backup point are cleared (for the bundled Valkey, run `valkey-cli FLUSHDB` inside `idekube-valkey-0` with the password from the release Secret's `valkey-password` key; for external Valkey, flush its database).
5. Scale the API servers back to their normal replica count:

   ```shell
   kubectl -n idekube scale statefulset/idekube-apiserver --replicas=2
   ```

6. **Review and resume workers.** Workers keep running during the restore. When their agents reconnect and detect that the database epoch moved backwards, they automatically enter a **maintenance** safety hold so workspaces and volumes created after the backup are not stopped or deleted. Open the **Workers** page, verify the state of each worker, and click **Resume** (into **Active** or **Cordoned**) once you are ready for reconciliation to proceed; see [Maintenance](workers.md#maintenance).

### With Docker Compose

On a [Docker Compose](../getting-started/install-docker.md) installation, start the same release with the same `IDEKUBE_SECRET_KEY` (and `IDEKUBE_PREVIOUS_SECRET_KEYS`), download the backup from the **Backups** page, and run steps 2 to 5 in the directory of `compose.yaml`:

```shell
docker compose stop apiserver
docker compose run --rm --no-deps -T apiserver restore - < <backup>.idekube.zst
docker compose exec valkey valkey-cli FLUSHDB
docker compose start apiserver
```

Then review and resume the workers as in step 6.
