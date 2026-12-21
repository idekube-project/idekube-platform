import type { Schemas } from '@/api/client'

type WorkerSummary = Pick<Schemas['WorkerOut'], 'online' | 'state'>
type WorkerDetail = Pick<Schemas['WorkerOut'], 'online' | 'state' | 'maintenance_reason' | 'agents'>

export const MANUAL_MAINTENANCE_REASON = 'an administrator put the worker in maintenance'

export type WorkerViewState =
  'online' | 'offline' | 'cordoned' | 'maintenance_manual' | 'maintenance_safety' | 'draining'

export interface WorkerClassification {
  state: WorkerViewState
  held: boolean
  safetyHeld: boolean
  draining: boolean
  canDrain: boolean
  canResume: boolean
  badge: { key: string; tone: 'soft' | 'warning' | 'muted' }
}

// During a rolling upgrade older APIs report only the cluster inventory.
export function withWorkerCapacity(worker: Schemas['WorkerOut']): Schemas['WorkerOut'] {
  if (worker.capacity) return worker
  const { cpu_m, memory_mb, accelerators } = worker.inventory
  return { ...worker, capacity: { cpu_m, memory_mb, accelerators, storage_mb: 0, capped: false } }
}

export function classifyWorker(worker: WorkerDetail): WorkerClassification {
  const agentHeld = worker.agents.some((a) => a.connected && Boolean(a.maintenance))
  const safetyHeld =
    Boolean(worker.maintenance_reason) ||
    worker.agents.some(
      (a) => a.connected && Boolean(a.maintenance) && a.maintenance !== MANUAL_MAINTENANCE_REASON,
    )
  const draining = worker.state === 'draining'
  const held = worker.state === 'maintenance' || agentHeld
  let state: WorkerViewState
  if (draining) state = 'draining'
  else if (worker.state === 'maintenance') {
    state = safetyHeld ? 'maintenance_safety' : 'maintenance_manual'
  } else if (!worker.online) state = 'offline'
  else if (worker.state === 'cordoned') state = 'cordoned'
  else state = 'online'

  return {
    state,
    held,
    safetyHeld,
    draining,
    canDrain: state === 'maintenance_manual' && worker.online,
    canResume: !draining && held,
    badge: workerStatus(worker),
  }
}

// What a worker's badge says: whether it takes new workspaces, and whether its agents are connected.
export function workerStatus(worker: WorkerSummary): {
  key: string
  tone: 'soft' | 'warning' | 'muted'
} {
  if (worker.state === 'draining') return { key: 'draining', tone: 'warning' }
  if (worker.state === 'maintenance') return { key: 'maintenance', tone: 'warning' }
  if (!worker.online) return { key: 'offline', tone: 'muted' }
  if (worker.state === 'cordoned') return { key: 'cordoned', tone: 'warning' }
  return { key: 'online', tone: 'soft' }
}
