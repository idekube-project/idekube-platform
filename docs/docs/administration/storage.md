---
title: Storage
---

## Volumes are PersistentVolumeClaims

Every volume becomes a `ReadWriteOnce` PersistentVolumeClaim named `vol-<id>` in the workspaces namespace, with the volume's size in MiB as its request. Because the access mode is `ReadWriteOnce`, a volume is mounted by at most one workspace.

The storage class is chosen in this order:

1. the class the user selected for the volume;
2. `cluster.storage_class`;
3. the cluster's default StorageClass.

Home volumes, created together with a workspace, always use the default (steps 2 and 3).

## Offering storage classes

`storage.storage_classes` lists the classes users may select when they create a volume. It is empty by default, which allows only the default class. Naming a class that is not listed fails with the code `unknown_storage_class`.

```yaml title="values.yaml"
settings:
  cluster:
    storage_class: fast-ssd
  storage:
    storage_classes: [fast-ssd, bulk-hdd]
```

## Behaviour to expect

- **Pending volumes.** With a class that binds on first use (`WaitForFirstConsumer`), a volume stays `pending` until a workspace that mounts it is scheduled. This is normal.
- **Growing.** Volumes only grow. The class must allow expansion; if the cluster rejects the change the volume reports `failed` with the cluster's message.
- **Deleting.** Deleting a volume deletes its claim. What happens to the underlying data follows the reclaim policy of the storage class.
- **Quota.** Volume sizes count against the owner's `storage_mb` quota. See [Quotas](quotas.md).

## Storage of the platform itself

The bundled PostgreSQL, Valkey and Prometheus each use one PersistentVolumeClaim, sized and placed with `postgresql.storage`, `valkey.storage` and `prometheus.storage` (`size` and `storageClass`). PostgreSQL holds all desired state: back it up.
