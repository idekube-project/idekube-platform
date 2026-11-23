---
title: Backups
---

The platform backs up its database to the [object store](storage.md#object-storage): every table, taken in one snapshot so that they agree, compressed with zstd, under `backups/<time>-<id>.idekube.zst`. The **Backups** page of the administration (`backup:manage`, which admins hold) lists them, takes one now and downloads one through a link signed for a quarter of an hour.

| `backup.` | Default | |
|---|---|---|
| `every_hours` | `24` | Take a backup this often; 0 takes none on its own. The hourly job `backup.take` looks whether one is due. |
| `keep` | `7` | Keep this many of the latest; older ones are removed from the object store. |

A backup is taken while the platform runs, in a read-only transaction that blocks nobody. One is taken at a time; a replica that dies while taking one leaves it running, and it is marked failed after six hours.

What a backup holds is all the platform keeps in its database: accounts with their password hashes, teams, templates, workspaces, volumes, the ledger, the audit log, the settings changed at runtime, and what it sealed with its secret key, such as tokens of Git accounts. Keep the bucket as private as the database. It does not hold what the object store keeps already, course files and archives of volumes, nor the deployment's own settings file and secrets.

## Restoring

`idekube restore <backup>` replaces what a database holds with a backup: the name of one in the object store, a file, or `-` for standard input. It brings the schema up to date first and refuses a backup taken of another schema than the release's: restore with the release that took the backup, then upgrade. The whole restore is one transaction, so a restore that fails leaves the database as it was. Foreign keys are put back once the tables are filled, which checks what they hold.

To recover an installation:

1. Install the same release, with the same `secretKey` (and `previousSecretKeys`), so that what the backup sealed opens again, and with the object store in its settings file if the backup is read from it.
2. Scale the API servers to zero.
3. Run the restore from a pod of the release, e.g. the first API server's, started with `kubectl -n idekube debug` or as a Job with the API server's image and environment:

   ```shell
   idekube restore backups/20261123T040000Z-42.idekube.zst
   ```

4. Scale the API servers back. Workers keep running meanwhile: their agents link again and the platform compares what their clusters hold with what it was given back, as after any [outage](workers.md#maintenance).
