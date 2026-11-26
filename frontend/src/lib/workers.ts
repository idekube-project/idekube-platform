import type { Schemas } from '@/api/client'

type Worker = Pick<Schemas['WorkerOut'], 'online' | 'state'>

// What a worker's badge says: whether it takes new workspaces, and whether its agents are connected.
export function workerStatus(worker: Worker): { key: string; tone: 'soft' | 'warning' | 'muted' } {
  if (worker.state === 'draining') return { key: 'draining', tone: 'warning' }
  if (worker.state === 'maintenance') return { key: 'maintenance', tone: 'warning' }
  if (!worker.online) return { key: 'offline', tone: 'muted' }
  if (worker.state === 'cordoned') return { key: 'cordoned', tone: 'warning' }
  return { key: 'online', tone: 'soft' }
}
