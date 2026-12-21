import { reactive } from 'vue'
import { useI18n } from 'vue-i18n'
import { ApiError, api, unwrap, type Schemas } from '@/api/client'
import { type Resource } from '@/api/query'
import { i18n } from '@/i18n'
import { errorText } from '@/i18n/errors'
import { useAction } from './action'
import { confirm } from './confirm'
import { toast } from './toast'

type Workspace = Schemas['WorkspaceOut']
type LifecycleAction = 'start' | 'stop' | 'restart'

const byId = (workspace: Workspace) => ({ params: { path: { workspace_id: workspace.id } } })

const KNOWN_STOP_REASONS = new Set([
  'idle',
  'credit',
  'volume_lost',
  'unschedulable',
  'disconnected',
  'max_runtime',
  'worker_drain',
])

/** Localizes a persisted workspace stop_reason, falling back for module-named reasons. */
export function stopReasonText(reason: string | undefined): string {
  const code = reason?.trim()
  if (!code) return ''
  const { t, te } = i18n.global
  const key = `workspace.stopReason.${code}`
  if (KNOWN_STOP_REASONS.has(code) && te(key)) return t(key)
  if (te(key)) return t(key)
  return t('workspace.stopReason.other', { reason: code })
}

/**
 * Extracts a safe relative workspace path + query string from `?rd=`, preserving
 * relative paths like `/lab?file=a.py` while rejecting protocol-relative or
 * non-HTTP URLs.
 */
export function requestedPath(rd: unknown): string {
  const raw = typeof rd === 'string' ? rd.trim() : ''
  if (!raw || raw.startsWith('//') || hasControlOrBackslash(raw)) return '/'
  const target = raw.startsWith('/') ? URL.parse(raw, 'http://localhost') : URL.parse(raw)
  if (!target || (target.protocol !== 'http:' && target.protocol !== 'https:')) return '/'
  return (target.pathname || '/') + target.search
}

function hasControlOrBackslash(value: string): boolean {
  for (let i = 0; i < value.length; i++) {
    const code = value.charCodeAt(i)
    if (code <= 0x1f || code === 0x7f || code === 0x5c) return true
  }
  return false
}

export function useWorkspaceActions() {
  const { t } = useI18n()
  const invalidate: Resource[] = ['workspaces', 'teams', 'volumes']
  const pending = reactive(new Map<string, LifecycleAction>())

  async function track<R>(workspace: Workspace, kind: LifecycleAction, run: () => Promise<R>) {
    pending.set(workspace.id, kind)
    try {
      return await run()
    } finally {
      if (pending.get(workspace.id) === kind) pending.delete(workspace.id)
    }
  }

  const start = useAction(
    (workspace: Workspace) =>
      track(workspace, 'start', () =>
        unwrap(api.POST('/v1/workspaces/{workspace_id}/start', byId(workspace))),
      ),
    { invalidate, diagnostics: true, success: ({ name }) => t('workspace.starting', { name }) },
  )
  const stop = useAction(
    (workspace: Workspace) =>
      track(workspace, 'stop', () =>
        unwrap(api.POST('/v1/workspaces/{workspace_id}/stop', byId(workspace))),
      ),
    { invalidate, success: ({ name }) => t('workspace.stopping', { name }) },
  )
  const restart = useAction(
    (workspace: Workspace) =>
      track(workspace, 'restart', async () => {
        const result = await unwrap(
          api.POST('/v1/workspaces/batch', {
            body: { ids: [workspace.id], action: 'restart' },
          }),
        )
        const failed = result.failed[workspace.id]
        if (failed) throw new ApiError(failed.code, failed.message, 0)
        return result
      }),
    { invalidate, diagnostics: true, success: ({ name }) => t('workspace.restarting', { name }) },
  )
  const remove = useAction(
    (workspace: Workspace) => unwrap(api.DELETE('/v1/workspaces/{workspace_id}', byId(workspace))),
    { invalidate, success: ({ name }) => t('workspace.deleted', { name }) },
  )

  const isPending = (id: string, kind?: LifecycleAction) => {
    const active = pending.get(id)
    return kind ? active === kind : active !== undefined
  }

  async function confirmRemove(workspace: Workspace) {
    const confirmed = await confirm({
      title: t('workspace.deleteTitle', { name: workspace.name }),
      body: t('workspace.deleteBody'),
      action: t('workspace.delete'),
    })
    if (!confirmed) return false
    try {
      await remove.mutateAsync(workspace)
      return true
    } catch {
      return false
    }
  }

  // The tab must be opened inside the click, before the session request resolves.
  async function open(workspace: Workspace, path = '/') {
    const tab = window.open('about:blank')
    try {
      const { url } = await unwrap(
        api.POST('/v1/workspaces/{workspace_id}/session', {
          ...byId(workspace),
          body: { path },
        }),
      )
      if (tab) {
        tab.opener = null
        tab.location.replace(url)
      } else location.assign(url)
    } catch (error) {
      tab?.close()
      toast.error(errorText(error))
    }
  }

  // Why a workspace is not changed alone, if it is not.
  const managedNote = (workspace: Workspace) =>
    workspace.managed ? t('workspace.managed', { name: workspace.managed.name }) : undefined

  return { start, stop, restart, isPending, confirmRemove, open, managedNote }
}
