import { workspaceOutPhaseValues } from '@/api/schema'

/** The phases a workspace goes through, as the API names them. */
export const PHASES = workspaceOutPhaseValues

export const TRANSITIONAL: ReadonlySet<string> = new Set([
  'pending',
  'starting',
  'stopping',
  'deleting',
])

export const phaseTone = (phase: string) =>
  phase === 'running' || phase === 'ready'
    ? 'brand'
    : phase === 'failed'
      ? 'danger'
      : phase === 'unreachable'
        ? 'warn'
        : TRANSITIONAL.has(phase)
          ? 'info'
          : 'neutral'
