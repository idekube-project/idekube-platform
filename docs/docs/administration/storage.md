---
title: Storage
---

## Volume classes

Volumes are created in **volume classes**, offered in the `worker` settings and, per worker, in its overrides; a volume is created on a worker that offers its class (see [Workers](workers.md#placement)). A class names the Kubernetes StorageClass behind it and whether volumes in it may grow:

```yaml title="values.yaml"
settings:
  worker:
    volume_classes:
      - name: standard        # what users choose; the first class is the default
        title: Standard
        storage_class: ""      # empty: the cluster's default StorageClass
        expandable: true
      - name: fast
        title: Fast SSD
        storage_class: ceph-rbd-ssd
        expandable: true
      - name: bulk
        title: Bulk HDD
        storage_class: nfs-hdd
        expandable: false
```

Users pick a class when they create a volume or a workspace's home volume; leaving it out takes the first. Naming a class that is not offered fails with the code `unknown_volume_class`. The default offers one class, `standard`, on the cluster's default StorageClass.

Removing a class later does not touch existing volumes in the cluster, but their claims can no longer be reconciled: they report `failed` until the class is offered again.

## Volumes are PersistentVolumeClaims

Every volume becomes a `ReadWriteOnce` PersistentVolumeClaim named `vol-<id>` in the workspaces namespace, with the volume's size in MiB as its request and the class's StorageClass. Because the access mode is `ReadWriteOnce`, a volume is mounted by at most one workspace.

## Behaviour to expect

- **Pending volumes.** With a StorageClass that binds on first use (`WaitForFirstConsumer`), a volume stays `pending` until a workspace that mounts it is scheduled. This is normal.
- **Growing.** Volumes only grow, and only in an `expandable` class; otherwise the request fails with `volume_fixed_size`. Mark a class expandable only if its StorageClass sets `allowVolumeExpansion`; if the cluster still rejects the change, the volume reports `failed` with the cluster's message.
- **Mounting.** Kubernetes cannot add a volume to a running pod, so attaching or detaching a volume restarts a running workspace. A volume can also be mounted from the moment a workspace is created.
- **Last use.** Every volume records when a running workspace last mounted it (`last_used_at`, to about five minutes), the basis for archiving volumes nobody uses.
- **Deleting.** Deleting a volume deletes its claim. What happens to the underlying data follows the reclaim policy of the StorageClass.
- **Quota.** Volume sizes count against the owner's `storage_mb` quota. See [Quotas](quotas.md).

## Object storage

Some plugins keep files outside the database: the [Canvas](../plugins/canvas.md) plugin keeps the course files of activities. They go to an S3-compatible object store such as AWS S3, MinIO, SeaweedFS or Ceph, set in the `object_storage` settings section:

```yaml
settings:
  object_storage:
    endpoint: https://s3.eu-west-1.amazonaws.com
    region: eu-west-1
    bucket: idekube           # it must exist
    prefix: production/       # every key starts with it
    access_key: ...
    secret_key: ...
    path_style: false         # true for most MinIO, SeaweedFS and Ceph installs
```

**Check the object store** on the settings page, or `POST /v1/object-storage/check`, reaches the bucket with the settings it has now. Add a lifecycle rule to the bucket that aborts incomplete multipart uploads after a day: an upload cut short leaves its parts behind otherwise.

The credentials stay with the control plane. A workspace that needs an object gets a link to it, signed for a quarter of an hour, through its worker's agent; workspaces therefore reach the object store directly. When they reach it at another address than the control plane does, set that address as the worker's `object_storage_endpoint`.

## Storage of the platform itself

The bundled PostgreSQL, Valkey and Prometheus each use one PersistentVolumeClaim, sized and placed with `postgresql.storage`, `valkey.storage` and `prometheus.storage` (`size` and `storageClass`). PostgreSQL holds all desired state: back it up.
