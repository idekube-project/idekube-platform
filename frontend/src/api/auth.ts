import { computed, ref } from 'vue'
import type { components } from './schema'

type Tokens = components['schemas']['Tokens']
type Me = components['schemas']['Me']

// The browser keeps several accounts signed in and acts as one of them, in
// every tab: the session it acts in is REFRESH_KEY's, the account it is
// ACCOUNT_KEY's, and the others wait in ACCOUNTS_KEY with their own refresh
// tokens, to switch to.
const REFRESH_KEY = 'idekube.refresh'
const ACCOUNT_KEY = 'idekube.account'
const ACCOUNTS_KEY = 'idekube.accounts'
const ACCESS_KEY = 'idekube.access'
const TEAM_KEY = 'idekube.team'
const INVITATION_KEY = 'idekube.invitation.token'
// Sentinel id used when parking a session whose account id is not yet known
// (e.g. clicking "Add account" before /v1/users/me resolves with a non-JWT token).
const PENDING_ACCOUNT = '__pending__'

const ACCESS_SKEW_MS = 30_000
const PROACTIVE_LEAD_MS = 60_000
const MIN_REFRESH_DELAY_MS = 5_000

function readLocal(key: string): string | null {
  try {
    return localStorage.getItem(key)
  } catch {
    return null
  }
}

function writeLocal(key: string, value: string) {
  try {
    localStorage.setItem(key, value)
  } catch {
    // Storage unavailable (e.g. storage-blocked third-party iframe).
  }
}

function removeLocal(key: string) {
  try {
    localStorage.removeItem(key)
  } catch {
    // Storage unavailable.
  }
}

function readSession(key: string): string | null {
  try {
    return sessionStorage.getItem(key)
  } catch {
    return null
  }
}

function writeSession(key: string, value: string) {
  try {
    sessionStorage.setItem(key, value)
  } catch {
    // Storage unavailable.
  }
}

function removeSession(key: string) {
  try {
    sessionStorage.removeItem(key)
  } catch {
    // Storage unavailable.
  }
}

export const invitationToken = () => readSession(INVITATION_KEY) ?? ''

export function storeInvitation(token: string) {
  if (token) writeSession(INVITATION_KEY, token)
  else removeSession(INVITATION_KEY)
}

function jwtSubject(token: string | null): string | null {
  if (!token) return null
  const parts = token.split('.')
  if (parts.length !== 3) return null
  try {
    const base64 = parts[1]!.replace(/-/g, '+').replace(/_/g, '/')
    const padded = base64.padEnd(base64.length + ((4 - (base64.length % 4)) % 4), '=')
    const payload = JSON.parse(atob(padded)) as { sub?: unknown }
    return typeof payload.sub === 'string' && payload.sub ? payload.sub : null
  } catch {
    return null
  }
}

/** An account signed in in this browser. */
export interface Account {
  id: string
  username: string
  name: string
  avatar?: string | null
  /** Who acts as it, in an impersonation: their account's id. */
  impersonator?: string
  /** The refresh token of a session waiting to be switched to. */
  refresh?: string
}

interface CachedAccess {
  token: string
  expiresAt: number
  account: string | null
  refresh?: string
}

export type SignOutReason = 'expired' | 'logout' | 'park'

export type SessionState =
  | { status: 'signed_out'; reason: SignOutReason | null; hasStoredRefresh: boolean }
  | { status: 'restoring'; hasStoredRefresh: true }
  | { status: 'restore_failed'; hasStoredRefresh: true }
  | { status: 'signed_in'; accountId: string | null; refreshDegraded: boolean }
  | { status: 'switching'; targetAccountId: string | null }

let accessToken: string | null = null
let accessExpiresAt = 0
let pending: Promise<boolean> | null = null
let refreshTimer: ReturnType<typeof setTimeout> | null = null

const storedRefreshRev = ref(0)

export const sessionState = ref<SessionState>({
  status: 'signed_out',
  reason: null,
  hasStoredRefresh: Boolean(readLocal(REFRESH_KEY)),
})

export const signedIn = computed({
  get: () => sessionState.value.status === 'signed_in',
  set: (value: boolean) => {
    if (value) {
      sessionState.value = {
        status: 'signed_in',
        accountId: activeAccount.value,
        refreshDegraded: false,
      }
    } else if (sessionState.value.status === 'signed_in') {
      sessionState.value = {
        status: 'signed_out',
        reason: null,
        hasStoredRefresh: Boolean(readLocal(REFRESH_KEY)),
      }
    }
  },
})
/** True when a refresh token is stored and the last refresh failed transiently. */
export const sessionRestoreError = computed(
  () =>
    sessionState.value.status === 'restore_failed' ||
    (sessionState.value.status === 'signed_in' && sessionState.value.refreshDegraded),
)
/** Why the active tab left a signed-in state, used to avoid leaking paths across accounts. */
export const signOutReason = computed<SignOutReason | null>(() =>
  sessionState.value.status === 'signed_out' ? sessionState.value.reason : null,
)

const resetListeners = new Set<() => void>()

/** Registers a cleanup hook run on every identity transition or sign-out. */
export function onSessionReset(listener: () => void): () => void {
  resetListeners.add(listener)
  return () => resetListeners.delete(listener)
}

/**
 * Clears all client-side state scoped to the active account (team selection,
 * sidecar tokens, query cache, open confirmation/reauth dialogs, access cache).
 */
export function resetSessionState() {
  removeSession(INVITATION_KEY)
  removeLocal(TEAM_KEY)
  removeSession(ACCESS_KEY)
  for (const listener of resetListeners) {
    try {
      listener()
    } catch {
      // One listener failing must not skip the remaining cleanup hooks.
    }
  }
}

export const hasStoredSession = () => {
  void storedRefreshRev.value
  return Boolean(readLocal(REFRESH_KEY))
}

function setStoredRefresh(token: string | null) {
  if (token === null) removeLocal(REFRESH_KEY)
  else writeLocal(REFRESH_KEY, token)
  storedRefreshRev.value++
}

function markRestoreFailed() {
  if (!hasStoredSession()) return
  if (sessionState.value.status === 'signed_in') {
    sessionState.value = { ...sessionState.value, refreshDegraded: true }
  } else {
    sessionState.value = { status: 'restore_failed', hasStoredRefresh: true }
  }
}

function teardownSession(opts: {
  reason: SignOutReason
  clearStorage: boolean
  dropActiveAccount: boolean
}) {
  accessToken = null
  accessExpiresAt = 0
  clearRefreshTimer()
  const active = readLocal(ACCOUNT_KEY) ?? activeAccount.value
  if (opts.clearStorage) {
    setStoredRefresh(null)
    removeLocal(ACCOUNT_KEY)
  }
  activeAccount.value = null
  if (opts.dropActiveAccount) {
    save(read().filter((a) => a.id !== active))
  }
  sessionState.value = {
    status: 'signed_out',
    reason: opts.reason,
    hasStoredRefresh: Boolean(readLocal(REFRESH_KEY)),
  }
  resetSessionState()
}

function clearRefreshTimer() {
  if (refreshTimer !== null) {
    clearTimeout(refreshTimer)
    refreshTimer = null
  }
}

function scheduleProactiveRefresh() {
  clearRefreshTimer()
  if (!accessToken || accessExpiresAt <= 0) return
  const remaining = accessExpiresAt - Date.now()
  if (remaining <= 0) return
  const lead = Math.min(PROACTIVE_LEAD_MS, Math.max(5_000, Math.floor(remaining / 3)))
  const delay = Math.max(MIN_REFRESH_DELAY_MS, remaining - lead)
  refreshTimer = setTimeout(() => {
    refreshTimer = null
    if (signedIn.value && hasStoredSession()) void refresh()
  }, delay)
}

function saveAccessCache(
  token: string,
  expiresAt: number,
  account: string | null,
  refreshToken: string,
) {
  if (expiresAt - Date.now() <= ACCESS_SKEW_MS) {
    removeSession(ACCESS_KEY)
    return
  }
  const entry: CachedAccess = {
    token,
    expiresAt,
    account,
    refresh: account ? undefined : refreshToken,
  }
  writeSession(ACCESS_KEY, JSON.stringify(entry))
}

function read(): Account[] {
  try {
    const list = JSON.parse(readLocal(ACCOUNTS_KEY) ?? '[]') as Account[]
    const active = readLocal(ACCOUNT_KEY)
    // An account neither in use nor waiting with a session is signed out.
    return Array.isArray(list) ? list.filter((a) => a.id === active || a.refresh) : []
  } catch {
    return []
  }
}

/** The accounts signed in in this browser, the one in use among them. */
export const accounts = ref<Account[]>(read())
/** The id of the account in use. */
export const activeAccount = ref<string | null>(readLocal(ACCOUNT_KEY))

function save(list: Account[]) {
  accounts.value = list
  writeLocal(ACCOUNTS_KEY, JSON.stringify(list))
}

function restoreAccessCache() {
  const storedRefresh = readLocal(REFRESH_KEY)
  if (!storedRefresh) {
    removeSession(ACCESS_KEY)
    return
  }
  const raw = readSession(ACCESS_KEY)
  if (!raw) return
  try {
    const cached = JSON.parse(raw) as Partial<CachedAccess>
    if (
      typeof cached.token !== 'string' ||
      typeof cached.expiresAt !== 'number' ||
      cached.expiresAt - Date.now() <= ACCESS_SKEW_MS
    ) {
      removeSession(ACCESS_KEY)
      return
    }
    const storedAccount = readLocal(ACCOUNT_KEY)
    if (cached.account) {
      if (storedAccount && cached.account !== storedAccount) {
        removeSession(ACCESS_KEY)
        return
      }
    } else if (cached.refresh && cached.refresh !== storedRefresh) {
      removeSession(ACCESS_KEY)
      return
    }
    accessToken = cached.token
    accessExpiresAt = cached.expiresAt
    if (!activeAccount.value && cached.account) activeAccount.value = cached.account
    sessionState.value = {
      status: 'signed_in',
      accountId: activeAccount.value,
      refreshDegraded: false,
    }
    scheduleProactiveRefresh()
  } catch {
    removeSession(ACCESS_KEY)
  }
}

restoreAccessCache()

export const getAccessToken = () => accessToken

// An email invitation opened while signed out belongs to this tab's next sign-in.
function beginSession() {
  const invitation = signedIn.value ? '' : invitationToken()
  resetSessionState()
  if (invitation) storeInvitation(invitation)
}

function applyTokens(tokens: Tokens, isNewSession: boolean) {
  const nextSubject = jwtSubject(tokens.access_token)
  if (isNewSession) beginSession()
  accessToken = tokens.access_token
  accessExpiresAt = tokens.expires_in > 0 ? Date.now() + tokens.expires_in * 1000 : 0
  setStoredRefresh(tokens.refresh_token)
  if (nextSubject) {
    writeLocal(ACCOUNT_KEY, nextSubject)
    activeAccount.value = nextSubject
  } else if (isNewSession) {
    removeLocal(ACCOUNT_KEY)
    activeAccount.value = null
  }
  saveAccessCache(
    tokens.access_token,
    accessExpiresAt,
    nextSubject ?? activeAccount.value,
    tokens.refresh_token,
  )
  sessionState.value = {
    status: 'signed_in',
    accountId: activeAccount.value,
    refreshDegraded: false,
  }
  scheduleProactiveRefresh()
}

export function setTokens(tokens: Tokens) {
  applyTokens(tokens, true)
}

export function clearTokens(reason: SignOutReason = 'expired') {
  teardownSession({ reason, clearStorage: true, dropActiveAccount: true })
}

/**
 * Records who the session acts as, once it is known, so that the browser
 * can come back to it.
 */
export function remember(me: Me) {
  const account: Account = {
    id: me.id,
    username: me.username,
    name: me.display_name || me.username,
    avatar: me.avatar_url,
    impersonator: me.impersonator?.id,
  }
  const list = read().filter((a) => a.id !== me.id && a.id !== PENDING_ACCOUNT)
  writeLocal(ACCOUNT_KEY, me.id)
  activeAccount.value = me.id
  save([...list, account])
  if (accessToken && accessExpiresAt > 0) {
    const currentRefresh = readLocal(REFRESH_KEY)
    if (currentRefresh) saveAccessCache(accessToken, accessExpiresAt, me.id, currentRefresh)
  }
}

let queue: Promise<unknown> = Promise.resolve()

// Serializes session mutations in this tab and, in secure contexts, across tabs
// so park/switchTo/signInAs/logout never race with an in-flight token rotation.
const exclusive = <T>(run: () => Promise<T>): Promise<T> => {
  const step = () =>
    navigator.locks ? (navigator.locks.request(REFRESH_KEY, run) as Promise<T>) : run()
  const next = queue.then(step, step)
  queue = next.then(
    () => undefined,
    () => undefined,
  )
  return next
}

// A rotation settles only the session it rotated: one signed out, or
// replaced by a new sign-in, while it was on the way stays as it now is.
async function rotate(retried = false): Promise<boolean> {
  const sent = readLocal(REFRESH_KEY)
  if (!sent) {
    clearTokens()
    return false
  }
  const accountAtStart = readLocal(ACCOUNT_KEY)
  if (sessionState.value.status !== 'signed_in') {
    sessionState.value = { status: 'restoring', hasStoredRefresh: true }
  }
  let response: Response
  try {
    response = await fetch('/v1/auth/refresh', {
      method: 'POST',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ refresh_token: sent }),
    })
  } catch {
    markRestoreFailed()
    return false
  }

  if (response.ok) {
    let tokens: Tokens | null
    try {
      tokens = (await response.json()) as Tokens
    } catch {
      markRestoreFailed()
      return false
    }
    if (!tokens?.access_token || !tokens?.refresh_token) {
      markRestoreFailed()
      return false
    }
    const now = readLocal(REFRESH_KEY)
    if (!now) return false
    if (now === sent || now === tokens.refresh_token) {
      applyTokens(tokens, false)
      return true
    }
    // Another tab rotated past our grace-window successor (e.g. R1 -> R2 -> R3)
    // for the same account: retry once with the latest stored token.
    if (!retried && readLocal(ACCOUNT_KEY) === accountAtStart) return rotate(true)
    return false
  }

  if (response.status === 401) {
    const now = readLocal(REFRESH_KEY)
    // Another tab rotated past the grace window while our request was in flight:
    // retry once with the current stored token instead of logging out.
    if (now && now !== sent) {
      if (!retried) return rotate(true)
      return false
    }
    if (now === sent || !now) clearTokens()
    return false
  }

  // Non-401 HTTP errors (400/403/404/408/429/5xx) are transient or proxy faults:
  // preserve localStorage so the session can recover.
  markRestoreFailed()
  return false
}

if (typeof window !== 'undefined') {
  window.addEventListener('storage', (event) => {
    if (event.key === REFRESH_KEY || event.key === null) {
      storedRefreshRev.value++
    }
    if (event.key === ACCOUNTS_KEY) {
      accounts.value = read()
      if (!readLocal(REFRESH_KEY) && signedIn.value) {
        const current = activeAccount.value
        const stillParked =
          Boolean(current) && accounts.value.some((a) => a.id === current && a.refresh)
        if (!stillParked) {
          teardownSession({ reason: 'logout', clearStorage: false, dropActiveAccount: false })
        }
      }
    }
    // Another tab signing out ends this tab's session too — unless it merely
    // parked the active account to sign in to another one.
    if ((event.key === REFRESH_KEY || event.key === null) && !readLocal(REFRESH_KEY)) {
      const current = activeAccount.value
      const parked = Boolean(current) && read().some((a) => a.id === current && a.refresh)
      if (!parked) {
        teardownSession({ reason: 'expired', clearStorage: false, dropActiveAccount: false })
      }
    } else if (
      event.key === REFRESH_KEY &&
      event.newValue &&
      sessionRestoreError.value &&
      !signedIn.value
    ) {
      void refresh()
    }
    // Another tab switched accounts: this one follows, from a clean slate.
    if (event.key === ACCOUNT_KEY && event.newValue && event.newValue !== activeAccount.value) {
      resetSessionState()
      window.location.reload()
    }
  })

  window.addEventListener('online', () => {
    if (sessionRestoreError.value && !signedIn.value && hasStoredSession()) void refresh()
  })
}

if (typeof document !== 'undefined') {
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState !== 'visible') return
    if (!signedIn.value || !hasStoredSession()) return
    if (accessExpiresAt > 0 && Date.now() >= accessExpiresAt - PROACTIVE_LEAD_MS) {
      void refresh()
    } else {
      scheduleProactiveRefresh()
    }
  })
}

export function refresh(): Promise<boolean> {
  pending ??= exclusive(() => rotate(false))
    .catch(() => {
      markRestoreFailed()
      return false
    })
    .finally(() => (pending = null))
  return pending
}

function stashActiveIntoAccounts() {
  const token = readLocal(REFRESH_KEY)
  if (!token) return
  const active =
    readLocal(ACCOUNT_KEY) ?? activeAccount.value ?? jwtSubject(accessToken) ?? PENDING_ACCOUNT
  const list = read()
  if (list.some((a) => a.id === active)) {
    save(list.map((a) => (a.id === active ? { ...a, refresh: token } : a)))
  } else {
    save([...list, { id: active, username: '', name: '', refresh: token }])
  }
}

function parkNow() {
  stashActiveIntoAccounts()
  teardownSession({ reason: 'park', clearStorage: true, dropActiveAccount: false })
}

/**
 * Sets the session in use aside, to sign in as another account or act as
 * one; it waits among the accounts to be switched back to.
 */
export function park(): Promise<void> {
  return exclusive(async () => {
    parkNow()
  })
}

/**
 * Acts as another account signed in in this browser, in every tab; the page
 * starts again, at where, as that account.
 */
export function switchTo(id: string, where = '/'): Promise<void> {
  return exclusive(async () => {
    const target = read().find((a) => a.id === id)
    if (!target?.refresh) return
    stashActiveIntoAccounts()
    resetSessionState()
    accessToken = null
    accessExpiresAt = 0
    clearRefreshTimer()
    // Overwrite REFRESH_KEY directly rather than removing it first so other
    // tabs never observe an intermediate signed-out state.
    setStoredRefresh(target.refresh)
    const targetAccountId = id === PENDING_ACCOUNT ? null : id
    if (targetAccountId === null) {
      removeLocal(ACCOUNT_KEY)
      activeAccount.value = null
    } else {
      writeLocal(ACCOUNT_KEY, targetAccountId)
      activeAccount.value = targetAccountId
    }
    sessionState.value = { status: 'switching', targetAccountId }
    save(read().map((a) => (a.id === id ? { ...a, refresh: undefined } : a)))
    window.location.assign(where)
  })
}

/**
 * Resumes a parked account from the sign-in screen, verifying its refresh token
 * first so an expired parked session is reported cleanly instead of silently
 * vanishing across a reload.
 */
export function resumeAccount(id: string): Promise<'ok' | 'expired' | 'error'> {
  return exclusive(async () => {
    const target = read().find((a) => a.id === id)
    if (!target?.refresh) return 'expired'
    let response: Response
    try {
      response = await fetch('/v1/auth/refresh', {
        method: 'POST',
        headers: { 'content-type': 'application/json' },
        body: JSON.stringify({ refresh_token: target.refresh }),
      })
    } catch {
      return 'error'
    }
    if (response.status === 401) {
      save(read().filter((a) => a.id !== id))
      return 'expired'
    }
    if (!response.ok) return 'error'
    let tokens: Tokens | null
    try {
      tokens = (await response.json()) as Tokens
    } catch {
      return 'error'
    }
    if (!tokens?.access_token || !tokens?.refresh_token) return 'error'
    beginSession()
    const nextSubject = jwtSubject(tokens.access_token) ?? (id === PENDING_ACCOUNT ? null : id)
    accessToken = tokens.access_token
    accessExpiresAt = tokens.expires_in > 0 ? Date.now() + tokens.expires_in * 1000 : 0
    setStoredRefresh(tokens.refresh_token)
    if (nextSubject) {
      writeLocal(ACCOUNT_KEY, nextSubject)
      activeAccount.value = nextSubject
    } else {
      removeLocal(ACCOUNT_KEY)
      activeAccount.value = null
    }
    save(read().map((a) => (a.id === id ? { ...a, refresh: undefined } : a)))
    saveAccessCache(tokens.access_token, accessExpiresAt, nextSubject, tokens.refresh_token)
    sessionState.value = {
      status: 'signed_in',
      accountId: activeAccount.value,
      refreshDegraded: false,
    }
    scheduleProactiveRefresh()
    return 'ok'
  })
}

/** Signs out and removes a parked account from this browser's account list. */
export async function removeAccount(id: string): Promise<void> {
  const refresh_token = await exclusive(async () => {
    const list = read()
    const target = list.find((a) => a.id === id)
    if (!target) return null
    save(list.filter((a) => a.id !== id))
    return target.refresh ?? null
  })
  if (refresh_token) {
    await fetch('/v1/auth/logout', {
      method: 'POST',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ refresh_token }),
    }).catch(() => undefined)
  }
}

/** Starts a session that was just signed in to, setting the one in use aside. */
export function signInAs(tokens: Tokens, where = '/'): Promise<void> {
  return exclusive(async () => {
    stashActiveIntoAccounts()
    resetSessionState()
    clearRefreshTimer()
    const nextSubject = jwtSubject(tokens.access_token)
    accessToken = tokens.access_token
    accessExpiresAt = tokens.expires_in > 0 ? Date.now() + tokens.expires_in * 1000 : 0
    setStoredRefresh(tokens.refresh_token)
    if (nextSubject) {
      writeLocal(ACCOUNT_KEY, nextSubject)
      activeAccount.value = nextSubject
    } else {
      removeLocal(ACCOUNT_KEY)
      activeAccount.value = null
    }
    saveAccessCache(tokens.access_token, accessExpiresAt, nextSubject, tokens.refresh_token)
    sessionState.value = {
      status: 'signed_in',
      accountId: activeAccount.value,
      refreshDegraded: false,
    }
    window.location.assign(where)
  })
}

/**
 * Signs the account in use out; the browser then acts as the account that
 * acted as it, or another one still signed in, if any.
 */
export async function logout() {
  const { refresh_token, leaving } = await exclusive(async () => {
    const token = readLocal(REFRESH_KEY)
    const activeId = readLocal(ACCOUNT_KEY) ?? activeAccount.value
    const active = read().find((a) => a.id === activeId)
    clearTokens('logout')
    return { refresh_token: token, leaving: active }
  })
  if (refresh_token)
    await fetch('/v1/auth/logout', {
      method: 'POST',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ refresh_token }),
    }).catch(() => undefined)
  const waiting = read().filter((a) => a.refresh)
  const next = waiting.find((a) => a.id === leaving?.impersonator) ?? waiting[0]
  if (next) await switchTo(next.id)
}
