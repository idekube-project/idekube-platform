import type { Schemas } from '@/api/client'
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

export type WorkspaceSummary = Pick<Schemas['WorkspaceOut'], 'phase' | 'desired' | 'url'>

export interface WorkspaceClassification {
  isDeleting: boolean
  isTransitional: boolean
  canOpen: boolean
  canStart: boolean
  canStop: boolean
  canRestart: boolean
  canEdit: boolean
  canDelete: boolean
}

export function classifyWorkspace(ws: WorkspaceSummary): WorkspaceClassification {
  const isDeleting = ws.phase === 'deleting'
  const wantRunning = ws.desired === 'running'
  return {
    isDeleting,
    isTransitional: TRANSITIONAL.has(ws.phase),
    canOpen: !isDeleting && ws.phase === 'running' && Boolean(ws.url),
    canStart: !isDeleting && !wantRunning,
    canStop: !isDeleting && wantRunning,
    canRestart: !isDeleting && wantRunning,
    canEdit: !isDeleting,
    canDelete: !isDeleting,
  }
}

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
