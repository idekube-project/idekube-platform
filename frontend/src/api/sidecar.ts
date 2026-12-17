import { queryOptions } from '@tanstack/vue-query'
import createClient from 'openapi-fetch'
import { type MaybeRefOrGetter, toValue } from 'vue'
import { onSessionReset } from './auth'
import { api, ApiError, HTTP_STATUS_CODES, unwrap } from './client'
import type { components, paths } from './sidecar.d'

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

function toError(response: Response, body: unknown): ApiError {
  const problem = body as Partial<components['schemas']['ErrorModel']> | null
  const detail = typeof problem?.detail === 'string' ? problem.detail.trim() : ''
  const title = typeof problem?.title === 'string' ? problem.title.trim() : ''
  return new ApiError(
    HTTP_STATUS_CODES[response.status] ?? (response.status >= 500 ? 'internal_error' : 'unknown'),
    detail || title || response.statusText || `HTTP ${response.status}`,
    response.status,
  )
}

async function workspaceFetch(request: Request) {
  try {
    return await fetch(request, { signal: request.signal })
  } catch (error) {
    if (!(error instanceof TypeError)) throw error
    // A failed fetch has no HTTP status. Never include the query or token.
    throw new ApiError('workspace_network', new URL(request.url).origin, 0)
  }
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
        return workspaceFetch(new Request(url.toString(), cloned))
      }
      return workspaceFetch(cloned)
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
        workspaceFetch(
          new Request(`${creds.url}/.idekube/api/files/content?${query}`, {
            method: 'PUT',
            headers: { 'X-Idekube-Token': creds.token },
            body: file,
          }),
        )
      let response = await put(current.creds)
      if (response.status === 401) {
        evict(workspace, current.entry)
        current = await credentials(workspace)
        response = await put(current.creds)
      }
      if (!response.ok) throw toError(response, await response.json().catch(() => null))
    },
  }
}

export async function call<T>(result: Promise<{ data?: T; error?: unknown; response: Response }>) {
  const { data, error, response } = await result
  if (!response.ok) throw toError(response, error)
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
      const folder = toValue(path)
      const { client } = await sidecar(toValue(workspace))
      return call(client.GET('/.idekube/api/files', { params: { query: { path: folder } } }))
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
