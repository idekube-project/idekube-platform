import type { Schemas } from '@/api/client'

type Volume = Schemas['VolumeOut']

/**
 * Whether a workspace on worker may mount volume: active (neither deleting nor
 * archived), and either shared, unattached (or already mounted by workspace),
 * or shared for mount-by-clone when ready, on that worker or on none yet.
 * An unknown worker (a workspace yet to be placed) takes any.
 */
export const mountable = (volume: Volume, workspace?: string, worker?: string | null) =>
  volume.phase !== 'deleting' &&
  volume.phase !== 'archived' &&
  volume.phase !== 'archiving' &&
  volume.phase !== 'restoring' &&
  !volume.archive &&
  (volume.shared ||
    volume.mounts.every(({ workspace_id }) => workspace_id === workspace) ||
    (volume.phase === 'ready' && volume.shares.some(({ access }) => access === 'clone'))) &&
  (!volume.worker_id || !worker || volume.worker_id === worker)

/** The worker the bound volumes among those picked fix, if any. */
export const boundWorker = (volumes: Volume[], picked: string[]) =>
  volumes.find(({ id, worker_id }) => worker_id && picked.includes(id))?.worker_id ?? undefined
