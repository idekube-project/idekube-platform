import type { Schemas } from '@/api/client'

type Worker = Pick<Schemas['WorkerOut'], 'online' | 'state'>

// What a worker's badge says: whether it takes new workspaces, and whether its agents are connected.
export function workerStatus(worker: Worker): { key: string; tone: 'brand' | 'warn' | 'neutral' } {
  if (worker.state === 'maintenance') return { key: 'maintenance', tone: 'warn' }
  if (!worker.online) return { key: 'offline', tone: 'neutral' }
  if (worker.state === 'cordoned') return { key: 'cordoned', tone: 'warn' }
  return { key: 'online', tone: 'brand' }
}
