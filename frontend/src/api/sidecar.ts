import { queryOptions } from '@tanstack/vue-query'
import createClient from 'openapi-fetch'
import { type MaybeRefOrGetter, toValue } from 'vue'
import { api, ApiError, unwrap } from './client'
import type { paths } from './sidecar.d'

interface Credentials {
  token: string
  url: string
  expires: number
}

const held = new Map<string, Promise<Credentials>>()

// A workspace token lasts a quarter of an hour; a new one is asked for a
// minute before it runs out.
function credentials(workspace: string): Promise<Credentials> {
  const cached = held.get(workspace)
  const fresh = (c: Credentials) => c.expires - Date.now() > 60_000
  const ask = () =>
    unwrap(
      api.POST('/v1/workspaces/{workspace_id}/token', {
        params: { path: { workspace_id: workspace } },
      }),
    ).then((t) => ({ token: t.token, url: t.url, expires: Date.parse(t.expires_at) }))
  const next = (cached ?? ask()).then((c) => (fresh(c) ? c : ask()))
  held.set(workspace, next)
  next.catch(() => held.delete(workspace))
  return next
}

const statusCodes: Record<number, string> = {
  401: 'unauthorized',
  403: 'forbidden',
  404: 'not_found',
  408: 'timeout',
  409: 'conflict',
  413: 'request_entity_too_large',
  429: 'too_many_requests',
  502: 'unavailable',
  503: 'unavailable',
  504: 'timeout',
}

async function toError(response: Response): Promise<ApiError> {
  const body = (await response.json().catch(() => ({}))) as { detail?: string; title?: string }
  const detail = body.detail?.trim() || ''
  const code =
    statusCodes[response.status] ??
    (response.status >= 500 || !detail ? 'internal_error' : String(response.status))
  return new ApiError(code, detail || body.title || response.statusText, response.status)
}

// The sidecar of a workspace, reached on the workspace's own host through its gateway.
export async function sidecar(workspace: string) {
  const c = await credentials(workspace)
  const headers = { 'X-Idekube-Token': c.token }
  const client = createClient<paths>({ baseUrl: c.url, headers })
  return {
    client,
    async upload(path: string, file: File, overwrite: boolean) {
      const query = new URLSearchParams({ path, overwrite: String(overwrite) })
      const response = await fetch(`${c.url}/.idekube/api/files/content?${query}`, {
        method: 'PUT',
        headers,
        body: file,
      })
      if (!response.ok) throw await toError(response)
    },
  }
}

export async function call<T>(result: Promise<{ data?: T; error?: unknown; response: Response }>) {
  const { data, response } = await result
  if (!response.ok) throw await toError(response)
  return data as T
}

// Downloads go straight from the workspace to the browser: a session
// ticket admits the one request, which the browser saves as a file.
export async function download(workspace: string, path: string) {
  const { url } = await unwrap(
    api.POST('/v1/workspaces/{workspace_id}/session', {
      params: { path: { workspace_id: workspace } },
      body: { path: `/.idekube/api/files/content?path=${encodeURIComponent(path)}` },
    }),
  )
  window.location.assign(url)
}

/** A workspace's files in a folder, as its sidecar lists them. */
export const filesQuery = (workspace: MaybeRefOrGetter<string>, path: MaybeRefOrGetter<string>) =>
  queryOptions({
    queryKey: ['sidecar', 'files', workspace, path] as const,
    queryFn: async () => {
      const { client } = await sidecar(toValue(workspace))
      return call(client.GET('/.idekube/api/files', { params: { query: { path: toValue(path) } } }))
    },
  })

/** A workspace's tasks, as its sidecar runs them. */
export const tasksQuery = (workspace: MaybeRefOrGetter<string>) =>
  queryOptions({
    queryKey: ['sidecar', 'tasks', workspace] as const,
    queryFn: async () => {
      const { client } = await sidecar(toValue(workspace))
      return call(client.GET('/.idekube/api/tasks'))
    },
  })
