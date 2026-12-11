import { workspaceOutPhaseValues } from '@/api/schema'

/** The phases a workspace goes through, as the API names them. */
export const PHASES = workspaceOutPhaseValues

export const TRANSITIONAL: ReadonlySet<string> = new Set([
  'pending',
  'starting',
  'stopping',
  'deleting',
  'archiving',
  'restoring',
])

export const phaseTone = (phase: string) =>
  phase === 'running' || phase === 'ready'
    ? 'soft'
    : phase === 'failed' || phase === 'lost'
      ? 'danger'
      : phase === 'unreachable' || phase === 'degraded'
        ? 'warning'
        : TRANSITIONAL.has(phase)
          ? 'info'
          : 'muted'
