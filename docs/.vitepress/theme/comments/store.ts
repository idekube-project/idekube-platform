import { computed, reactive } from 'vue'
import type { Anchor, Comment, CommentFile } from '../../comments/types'

const API = '/__prd_comments'
const PANEL_KEY = 'prd-comments:panel-open'

export const store = reactive({
  /** False when the dev-server API is absent; all comment UI is hidden then. */
  enabled: false,
  page: '',
  author: '',
  comments: [] as Comment[],
  panelOpen: false,
  showResolved: false,
  error: ''
})

export const openCount = computed(() => store.comments.filter((c) => c.status === 'open').length)

export function setPanelOpen(open: boolean) {
  store.panelOpen = open
  try {
    localStorage.setItem(PANEL_KEY, open ? '1' : '0')
  } catch {}
}

export function restorePanelOpen() {
  try {
    store.panelOpen = localStorage.getItem(PANEL_KEY) === '1'
  } catch {}
}

async function request<T>(method: string, id: string | null, body?: unknown): Promise<T> {
  const url = `${API}/${id ? encodeURIComponent(id) : ''}?page=${encodeURIComponent(store.page)}`
  const res = await fetch(url, {
    method,
    headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body)
  })
  const data = await res.json().catch(() => ({}))
  if (!res.ok) throw new Error(data.error || `HTTP ${res.status}`)
  return data as T
}

async function run<T>(fn: () => Promise<T>): Promise<T | undefined> {
  store.error = ''
  try {
    return await fn()
  } catch (e: any) {
    store.error = `评论保存失败：${e?.message ?? e}`
  }
}

export async function load(page: string) {
  store.page = page
  try {
    const data = await request<CommentFile & { author: string }>('GET', null)
    if (store.page !== page) return
    store.comments = data.comments
    store.author = data.author
    store.enabled = true
  } catch {
    store.enabled = false
    store.comments = []
  }
}

function replace(c: Comment) {
  const i = store.comments.findIndex((x) => x.id === c.id)
  if (i >= 0) store.comments[i] = c
}

export const create = (anchor: Anchor | null, body: string) =>
  run(async () => {
    const c = await request<Comment>('POST', null, { anchor, body })
    store.comments.push(c)
    return c
  })

export const update = (id: string, patch: { body?: string; status?: Comment['status']; reply?: string }) =>
  run(async () => {
    const c = await request<Comment>('PATCH', id, patch)
    replace(c)
    return c
  })

export const remove = (id: string) =>
  run(async () => {
    await request('DELETE', id)
    store.comments = store.comments.filter((x) => x.id !== id)
    return true
  })
