import type { Schemas } from '@/api/client'

type Volume = Schemas['VolumeOut']

export const mountable = (
  volume: Volume,
  workspace?: string,
  worker?: string | null,
  access?: Schemas['ShareOut']['access'],
) =>
  volume.mountable &&
  (!volume.worker_id || !worker || volume.worker_id === worker) &&
  (access === 'clone'
    ? volume.phase === 'ready'
    : volume.shared || volume.mounts.every(({ workspace_id }) => workspace_id === workspace))

/** The worker the bound volumes among those picked fix, if any. */
export const boundWorker = (volumes: Volume[], picked: string[]) =>
  volumes.find(({ id, worker_id }) => worker_id && picked.includes(id))?.worker_id ?? undefined

/** Whether any mount row has not chosen a volume yet. */
export const hasIncompleteMounts = (mounts: Schemas['Mount'][]): boolean =>
  mounts.some(({ volume_id }) => !volume_id)

/** Keeps selected mounts and omits empty sub_path for clean API payloads and comparisons. */
export const normalizeMounts = (mounts: Schemas['Mount'][]): Schemas['Mount'][] =>
  mounts
    .filter(({ volume_id }) => volume_id)
    .map(({ volume_id, mount_path, sub_path, read_only }) => ({
      volume_id,
      mount_path,
      ...(sub_path ? { sub_path } : {}),
      read_only: !!read_only,
    }))
