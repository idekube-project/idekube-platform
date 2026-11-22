import { type Resource } from '@/api/query'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { errorText } from '@/i18n/errors'
import { useAction } from './action'
import { confirm } from './confirm'
import { toast } from './toast'

type Workspace = Schemas['WorkspaceOut']

const byId = (workspace: Workspace) => ({ params: { path: { workspace_id: workspace.id } } })

export function useWorkspaceActions() {
  const { t } = useI18n()
  const invalidate: Resource[] = ['workspaces', 'teams', 'volumes']

  const start = useAction(
    (workspace: Workspace) =>
      unwrap(api.POST('/v1/workspaces/{workspace_id}/start', byId(workspace))),
    { invalidate },
  )
  const stop = useAction(
    (workspace: Workspace) =>
      unwrap(api.POST('/v1/workspaces/{workspace_id}/stop', byId(workspace))),
    { invalidate },
  )
  const remove = useAction(
    (workspace: Workspace) => unwrap(api.DELETE('/v1/workspaces/{workspace_id}', byId(workspace))),
    { invalidate, success: ({ name }) => t('workspace.deleted', { name }) },
  )

  async function confirmRemove(workspace: Workspace) {
    const confirmed = await confirm({
      title: t('workspace.deleteTitle', { name: workspace.name }),
      body: t('workspace.deleteBody'),
      action: t('workspace.delete'),
    })
    if (confirmed) remove.mutate(workspace)
    return confirmed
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

  return { start, stop, confirmRemove, open, managedNote }
}
