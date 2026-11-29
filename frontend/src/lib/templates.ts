import { isMap, isSeq, parseDocument, Scalar, YAMLMap, YAMLSeq } from 'yaml'
import type { Schemas } from '@/api/client'
import { cores, size } from './format'

export type Template = Schemas['TemplateOut']
export type Revision = Schemas['RevisionOut']
export type Spec = Schemas['Spec']

export type Tone = 'muted' | 'soft' | 'info' | 'warning' | 'danger'

export const STATUS_TONE: Record<Revision['status'], Tone> = {
  draft: 'muted',
  pending: 'info',
  approved: 'soft',
  rejected: 'danger',
  withdrawn: 'muted',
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

export interface TaskDraft {
  name: string
  init: string
  command: string
  root: boolean
}

export interface ExtractedTasks {
  tasks: TaskDraft[]
  parseError: string | null
  hasCustomEntrypoint: boolean
}

export const MAX_TEMPLATE_TASKS = 16
export const MAX_TASK_SCRIPT_BYTES = 16384

export function rootTasksOf(
  spec?: { tasks?: { name: string; root?: boolean }[] } | null,
): string[] {
  return (spec?.tasks ?? []).filter((t) => t.root).map((t) => t.name)
}

export function hasRootTasks(
  spec?: { tasks?: { name: string; root?: boolean }[] } | null,
): boolean {
  return rootTasksOf(spec).length > 0
}

export function tasksEqual(a: TaskDraft[], b: TaskDraft[]): boolean {
  if (a.length !== b.length) return false
  return a.every(
    (item, i) =>
      item.name === b[i]!.name &&
      item.init === b[i]!.init &&
      item.command === b[i]!.command &&
      item.root === b[i]!.root,
  )
}

export function extractTasks(source: string): ExtractedTasks {
  const doc = parseDocument(source)
  if (doc.errors.length > 0) {
    return { tasks: [], parseError: doc.errors[0]!.message, hasCustomEntrypoint: false }
  }
  const root = doc.contents
  if (root === null) {
    return { tasks: [], parseError: null, hasCustomEntrypoint: false }
  }
  if (!isMap(root)) {
    return { tasks: [], parseError: 'template must be a YAML mapping', hasCustomEntrypoint: false }
  }
  const cmdNode = root.get('command', true)
  const hasCustomEntrypoint = isSeq(cmdNode) && cmdNode.items.length > 0
  const node = root.get('tasks', true)
  if (node === undefined || node === null) {
    return { tasks: [], parseError: null, hasCustomEntrypoint }
  }
  if (!isSeq(node)) {
    return { tasks: [], parseError: 'tasks must be a YAML sequence', hasCustomEntrypoint }
  }
  const tasks: TaskDraft[] = node.items.map((item) => {
    if (!isMap(item)) return { name: '', init: '', command: '', root: false }
    const str = (key: string) => {
      const v = item.get(key)
      return typeof v === 'string' ? v : ''
    }
    return {
      name: str('name'),
      init: str('init'),
      command: str('command'),
      root: item.get('root') === true,
    }
  })
  return { tasks, parseError: null, hasCustomEntrypoint }
}

/**
 * Updates ONLY the top-level `tasks` sequence in `source` using the YAML AST,
 * preserving comments, key order, unknown `x-*` fields, and plugin extensions.
 * Omits `root` when false to keep standard YAML concise; emits `root: true` explicitly.
 */
export function patchTasks(source: string, tasks: TaskDraft[]): string {
  const doc = parseDocument(source)
  if (doc.errors.length > 0 || !isMap(doc.contents)) return source
  const root = doc.contents

  if (tasks.length === 0) {
    doc.delete('tasks')
    return doc.toString({ lineWidth: 0 })
  }

  const oldSeq = root.get('tasks', true)
  const oldMaps = isSeq(oldSeq) ? oldSeq.items.filter(isMap) : []
  const used = new Set<YAMLMap>()
  const matched: (YAMLMap | undefined)[] = new Array(tasks.length)

  // Match existing task nodes by unique name first so reordering preserves
  // comments and unknown x-* fields inside each task.
  for (let i = 0; i < tasks.length; i++) {
    const name = tasks[i]!.name
    if (!name) continue
    const found = oldMaps.find((m) => !used.has(m) && m.get('name') === name)
    if (found) {
      matched[i] = found
      used.add(found)
    }
  }
  // Preserve per-task metadata across in-place renames when the count did not change.
  if (tasks.length === oldMaps.length) {
    for (let i = 0; i < tasks.length; i++) {
      if (!matched[i] && !used.has(oldMaps[i]!)) {
        matched[i] = oldMaps[i]!
        used.add(oldMaps[i]!)
      }
    }
  }

  const seq = new YAMLSeq()
  if (isSeq(oldSeq)) {
    seq.commentBefore = oldSeq.commentBefore
    seq.comment = oldSeq.comment
  }
  for (let i = 0; i < tasks.length; i++) {
    const t = tasks[i]!
    const map: YAMLMap<unknown, unknown> = matched[i]
      ? (matched[i]!.clone() as YAMLMap<unknown, unknown>)
      : new YAMLMap<unknown, unknown>()
    map.set('name', t.name)
    if (t.root) {
      map.set('root', true)
    } else {
      map.delete('root')
    }
    setScriptField(map, 'init', t.init)
    setScriptField(map, 'command', t.command)
    seq.add(map)
  }
  doc.set('tasks', seq)
  return doc.toString({ lineWidth: 0 })
}

function setScriptField(map: YAMLMap, key: 'init' | 'command', value: string) {
  if (!value) {
    map.delete(key)
    return
  }
  const scalar = new Scalar(value)
  if (value.includes('\n')) scalar.type = Scalar.BLOCK_LITERAL
  map.set(key, scalar)
}
