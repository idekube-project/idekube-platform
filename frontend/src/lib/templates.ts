import {
  type Document,
  isMap,
  isScalar,
  isSeq,
  parseDocument,
  Scalar,
  visit,
  YAMLMap,
  YAMLSeq,
} from 'yaml'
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

function taskDocument(source: string) {
  const doc: Document = parseDocument(source, { merge: true })
  if (doc.errors.length) throw doc.errors[0]
  if (doc.contents !== null && !isMap(doc.contents))
    throw new Error('template must be a YAML mapping')
  const value = (doc.toJS() ?? {}) as { tasks?: unknown; command?: unknown }
  if (value.tasks != null && !Array.isArray(value.tasks))
    throw new Error('tasks must be a YAML sequence')
  return { doc, tasks: (value.tasks ?? []) as unknown[], command: value.command }
}

function taskDraft(value: unknown): TaskDraft {
  const item = (value ?? {}) as Record<string, unknown>
  const str = (key: string) => (typeof item[key] === 'string' ? item[key] : '')
  return { name: str('name'), init: str('init'), command: str('command'), root: item.root === true }
}

export function extractTasks(source: string): ExtractedTasks {
  try {
    const { tasks, command } = taskDocument(source)
    return {
      tasks: tasks.map(taskDraft),
      parseError: null,
      hasCustomEntrypoint: Array.isArray(command) && command.length > 0,
    }
  } catch (err) {
    return { tasks: [], parseError: String((err as Error).message), hasCustomEntrypoint: false }
  }
}

/**
 * Updates ONLY the top-level `tasks` sequence in `source` using the YAML AST,
 * preserving comments, key order, unknown `x-*` fields, and plugin extensions.
 * Writes explicit overrides when a changed field was inherited through a YAML merge.
 */
export function patchTasks(source: string, tasks: TaskDraft[]): string {
  let parsed: ReturnType<typeof taskDocument>
  try {
    parsed = taskDocument(source)
  } catch {
    return source
  }
  const { doc, tasks: previous } = parsed
  if (doc.contents === null) doc.contents = doc.createNode({})
  const root = doc.contents as YAMLMap
  const oldSeq = root.get('tasks', true)
  if (isSeq(oldSeq)) {
    // Task edits may remove or move anchors; preserve their consumers' values
    // before changing the sequence, including aliases outside the task list.
    const anchors = new Set<unknown>()
    visit(oldSeq, {
      Value: (_, node) => {
        if (node.anchor) anchors.add(node)
      },
    })
    visit(doc, {
      Alias: (_, node) => {
        if (!anchors.has(node.resolve(doc))) return
        const replacement = doc.createNode(node.toJS(doc))
        replacement.comment = node.comment
        replacement.commentBefore = node.commentBefore
        replacement.spaceBefore = node.spaceBefore
        return replacement
      },
    })
  }

  if (tasks.length === 0) {
    if (root.has('tasks')) doc.delete('tasks')
    if ((doc.toJS() as { tasks?: unknown }).tasks != null) doc.set('tasks', [])
    return doc.toString({ lineWidth: 0 })
  }

  const oldMaps: { map: YAMLMap; task: TaskDraft }[] = previous.map((value, index) => {
    const node = isSeq(oldSeq) ? oldSeq.items[index] : undefined
    const resolved = isMap(node) ? node : doc.createNode(value)
    return { map: isMap(resolved) ? resolved : new YAMLMap(), task: taskDraft(value) }
  })
  const used = new Set<number>()
  const matched: (number | undefined)[] = new Array(tasks.length)

  // Match existing task nodes by unique name first so reordering preserves
  // comments and unknown x-* fields inside each task.
  for (let i = 0; i < tasks.length; i++) {
    const name = tasks[i]!.name
    if (!name) continue
    const found = oldMaps.findIndex((m, index) => !used.has(index) && m.task.name === name)
    if (found !== -1) {
      matched[i] = found
      used.add(found)
    }
  }
  // Preserve per-task metadata across in-place renames when the count did not change.
  if (tasks.length === oldMaps.length) {
    for (let i = 0; i < tasks.length; i++) {
      if (matched[i] === undefined && !used.has(i)) {
        matched[i] = i
        used.add(i)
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
    const old = matched[i] === undefined ? undefined : oldMaps[matched[i]!]
    const map = old ? (old.map.clone() as YAMLMap) : new YAMLMap()
    if (!old || t.name !== old.task.name) map.set('name', t.name)
    if ((!old && t.root) || (old && t.root !== old.task.root)) map.set('root', t.root)
    for (const key of ['init', 'command'] as const) {
      if (old && t[key] === old.task[key]) continue
      if (t[key] || old) setScriptField(map, key, t[key])
    }
    seq.add(map)
  }
  doc.set('tasks', seq)
  return doc.toString({ lineWidth: 0 })
}

function setScriptField(map: YAMLMap, key: 'init' | 'command', value: string) {
  const previous = map.get(key, true)
  const scalar = new Scalar(value)
  if (isScalar(previous)) scalar.anchor = previous.anchor
  if (value.includes('\n')) scalar.type = Scalar.BLOCK_LITERAL
  map.set(key, scalar)
}
