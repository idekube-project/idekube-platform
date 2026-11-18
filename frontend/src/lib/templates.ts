import type { Schemas } from '@/api/client'
import { cores, size } from './format'

export type Template = Schemas['TemplateOut']
export type Revision = Schemas['RevisionOut']
export type Spec = Schemas['Spec']

export type Tone = 'neutral' | 'brand' | 'info' | 'warn' | 'danger'

export const STATUS_TONE: Record<Revision['status'], Tone> = {
  draft: 'neutral',
  pending: 'info',
  approved: 'brand',
  rejected: 'danger',
  withdrawn: 'neutral',
}

// The revision that describes a template: what it publishes, else what is being written.
export const described = (template: Template) => template.published ?? template.open

export function resources(
  spec: Spec,
  t: (key: string, values?: Record<string, unknown>) => string,
  locale: string,
): string {
  const { cpu_m, memory_mb, storage_mb, gpu, accelerator } = spec.resources
  return [
    `${cores(cpu_m, locale)} vCPU`,
    size(memory_mb, locale),
    accelerator && gpu ? `${gpu} × ${accelerator}` : '',
    spec.home ? t('template.disk', { size: size(storage_mb, locale) }) : '',
  ]
    .filter(Boolean)
    .join(' · ')
}
