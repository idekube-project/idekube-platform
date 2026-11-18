export const PHASES = [
  'pending',
  'starting',
  'running',
  'stopping',
  'stopped',
  'failed',
  'deleting',
  'unreachable',
] as const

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
