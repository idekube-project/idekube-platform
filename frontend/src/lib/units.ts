// The units a setting's number may be of (the schema's x-unit), and the
// scales a person reads and writes it in: 900 seconds is 15 minutes.
export type Unit =
  | 'seconds'
  | 'milliseconds'
  | 'hours'
  | 'days'
  | 'bytes'
  | 'mebibytes'
  | 'megabits'
  | 'millicores'
  | 'percent'

export interface Scale {
  // The key of its name among the messages' units.
  name: string
  // How many of the stored unit one of it is.
  factor: number
}

export const SCALES: Record<Unit, Scale[]> = {
  seconds: [
    { name: 'seconds', factor: 1 },
    { name: 'minutes', factor: 60 },
    { name: 'hours', factor: 3600 },
    { name: 'days', factor: 86400 },
  ],
  milliseconds: [
    { name: 'milliseconds', factor: 1 },
    { name: 'seconds', factor: 1000 },
  ],
  hours: [
    { name: 'hours', factor: 1 },
    { name: 'days', factor: 24 },
  ],
  days: [{ name: 'days', factor: 1 }],
  bytes: [
    { name: 'bytes', factor: 1 },
    { name: 'kibibytes', factor: 1024 },
    { name: 'mebibytes', factor: 1024 * 1024 },
  ],
  mebibytes: [
    { name: 'mebibytes', factor: 1 },
    { name: 'gibibytes', factor: 1024 },
  ],
  megabits: [
    { name: 'megabits', factor: 1 },
    { name: 'gigabits', factor: 1000 },
  ],
  millicores: [{ name: 'cores', factor: 1000 }],
  percent: [{ name: 'percent', factor: 1 }],
}

// The largest scale the value is a whole number of; the smallest for zero
// or a value none divides.
export function scaleOf(unit: Unit, value: number | null | undefined): Scale {
  const scales = SCALES[unit]
  if (!value) return scales[0]!
  return [...scales].reverse().find(({ factor }) => value % factor === 0) ?? scales[0]!
}
