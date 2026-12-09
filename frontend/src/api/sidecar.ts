import { queryOptions } from '@tanstack/vue-query'
import createClient from 'openapi-fetch'
import { type MaybeRefOrGetter, toValue } from 'vue'
import { onSessionReset } from './auth'
import { api, ApiError, unwrap } from './client'
import type { paths } from './sidecar.d'

interface Credentials {
  token: string
  url: string
  expires: number
}

const held = new Map<string, Promise<Credentials>>()
let sessionGen = 0

/** Clears all cached workspace sidecar tokens (called on every session reset). */
export function clearSidecarTokens() {
  sessionGen += 1
  held.clear()
}

onSessionReset(clearSidecarTokens)

function evict(workspace: string, stale?: Promise<Credentials>) {
  if (!stale || held.get(workspace) === stale) held.delete(workspace)
}

function getEntry(workspace: string): Promise<Credentials> {
  const existing = held.get(workspace)
  if (existing) return existing
  const gen = sessionGen
  const entry = unwrap(
    api.POST('/v1/workspaces/{workspace_id}/token', {
      params: { path: { workspace_id: workspace } },
    }),
  ).then((t) => {
    const creds = { token: t.token, url: t.url, expires: Date.parse(t.expires_at) }
    // Discard tokens minted before an identity transition completed.
    if (gen !== sessionGen) evict(workspace, entry)
    return creds
  })
  held.set(workspace, entry)
  entry.catch(() => evict(workspace, entry))
  return entry
}

// A workspace token lasts a quarter of an hour; a new one is asked for a
// minute before it runs out.
async function credentials(
  workspace: string,
): Promise<{ creds: Credentials; entry: Promise<Credentials> }> {
  let entry = getEntry(workspace)
  let creds = await entry
  if (creds.expires - Date.now() <= 60_000) {
    evict(workspace, entry)
    entry = getEntry(workspace)
    creds = await entry
  }
  return { creds, entry }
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
  return new ApiError(
    code,
    detail || body.title || response.statusText || `HTTP ${response.status}`,
    response.status,
  )
}

// The sidecar of a workspace, reached on the workspace's own host through its gateway.
export async function sidecar(workspace: string) {
  let current = await credentials(workspace)
  const send = async (request: Request): Promise<Response> => {
    const attempt = (creds: Credentials) => {
      const cloned = request.clone()
      cloned.headers.set('X-Idekube-Token', creds.token)
      const url = new URL(cloned.url)
      const base = new URL(creds.url)
      if (url.origin !== base.origin) {
        url.protocol = base.protocol
        url.host = base.host
        return fetch(new Request(url.toString(), cloned), { signal: request.signal })
      }
      return fetch(cloned, { signal: request.signal })
    }
    const response = await attempt(current.creds)
    if (response.status !== 401) return response
    // Evict stale token (e.g. after workspace pod restart) and retry once with a fresh one.
    evict(workspace, current.entry)
    current = await credentials(workspace)
    return attempt(current.creds)
  }
  const client = createClient<paths>({ baseUrl: current.creds.url, fetch: send })
  return {
    client,
    async upload(path: string, file: File, overwrite: boolean) {
      const query = new URLSearchParams({ path, overwrite: String(overwrite) })
      const put = (creds: Credentials) =>
        fetch(`${creds.url}/.idekube/api/files/content?${query}`, {
          method: 'PUT',
          headers: { 'X-Idekube-Token': creds.token },
          body: file,
        })
      let response = await put(current.creds)
      if (response.status === 401) {
        evict(workspace, current.entry)
        current = await credentials(workspace)
        response = await put(current.creds)
      }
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
