import { expect, test } from 'vitest'
import type { Schemas } from '@/api/client'
import { classifyWorker, withWorkerCapacity } from './workers'

test('only connected agents hold an active worker in maintenance', () => {
  const worker = {
    online: true,
    state: 'active',
    maintenance_reason: '',
    agents: [{ connected: false, maintenance: 'previous restore' }],
  } as Schemas['WorkerOut']
  expect(classifyWorker(worker)).toMatchObject({ held: false, canResume: false, safetyHeld: false })
  worker.agents[0]!.connected = true
  expect(classifyWorker(worker)).toMatchObject({ held: true, canResume: true, safetyHeld: true })
  worker.state = 'draining'
  expect(classifyWorker(worker).canResume).toBe(false)
})

test('capacity falls back to inventory only on older API responses', () => {
  const inventory = { cpu_m: 500, memory_mb: 1000, accelerators: { gpu: 1 } }
  const details: Schemas['Inventory'] = {
    ...inventory,
    largest_cpu_m: 500,
    largest_memory_mb: 1000,
    reported_at: '2026-01-01T00:00:00Z',
    fixed_storage_classes: [],
    runtime_classes: [],
    storage_classes: [],
  }
  const legacy = { inventory: details } as Schemas['WorkerOut']
  expect(withWorkerCapacity(legacy).capacity).toEqual({
    ...inventory,
    storage_mb: 0,
    capped: false,
  })
  const current = {
    ...legacy,
    capacity: { ...inventory, cpu_m: 100, storage_mb: 1000, capped: true },
  }
  expect(withWorkerCapacity(current)).toBe(current)
})
