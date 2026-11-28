import { ref } from 'vue'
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

let accessToken: string | null = null
let pending: Promise<boolean> | null = null

export const signedIn = ref(false)

function read(): Account[] {
  try {
    const list = JSON.parse(localStorage.getItem(ACCOUNTS_KEY) ?? '[]') as Account[]
    const active = localStorage.getItem(ACCOUNT_KEY)
    // An account neither in use nor waiting with a session is signed out.
    return Array.isArray(list) ? list.filter((a) => a.id === active || a.refresh) : []
  } catch {
    return []
  }
}

/** The accounts signed in in this browser, the one in use among them. */
export const accounts = ref<Account[]>(read())
/** The id of the account in use. */
export const activeAccount = ref(localStorage.getItem(ACCOUNT_KEY))

function save(list: Account[]) {
  accounts.value = list
  localStorage.setItem(ACCOUNTS_KEY, JSON.stringify(list))
}

export const getAccessToken = () => accessToken

export function setTokens(tokens: Tokens) {
  accessToken = tokens.access_token
  localStorage.setItem(REFRESH_KEY, tokens.refresh_token)
  signedIn.value = true
}

export function clearTokens() {
  accessToken = null
  const active = localStorage.getItem(ACCOUNT_KEY)
  localStorage.removeItem(REFRESH_KEY)
  localStorage.removeItem(ACCOUNT_KEY)
  activeAccount.value = null
  save(read().filter((a) => a.id !== active))
  signedIn.value = false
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
  const list = read().filter((a) => a.id !== me.id)
  localStorage.setItem(ACCOUNT_KEY, me.id)
  activeAccount.value = me.id
  save([...list, account])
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
async function rotate(): Promise<boolean> {
  const refresh_token = localStorage.getItem(REFRESH_KEY)
  if (!refresh_token) {
    clearTokens()
    return false
  }
  const response = await fetch('/v1/auth/refresh', {
    method: 'POST',
    headers: { 'content-type': 'application/json' },
    body: JSON.stringify({ refresh_token }),
  })
  const tokens: Tokens | null = response.ok ? await response.json() : null
  const now = localStorage.getItem(REFRESH_KEY)
  if (now !== refresh_token && now !== tokens?.refresh_token) return false
  if (tokens) setTokens(tokens)
  else if (response.status < 500) clearTokens()
  return response.ok
}

window.addEventListener('storage', (event) => {
  // Another tab signing out ends this tab's session too.
  if ((event.key === REFRESH_KEY || event.key === null) && !localStorage.getItem(REFRESH_KEY)) {
    accessToken = null
    signedIn.value = false
  }
  if (event.key === ACCOUNTS_KEY) accounts.value = read()
  // Another tab switched accounts: this one follows, from a clean slate.
  if (event.key === ACCOUNT_KEY && event.newValue && event.newValue !== activeAccount.value)
    window.location.reload()
})

export function refresh(): Promise<boolean> {
  pending ??= exclusive(rotate)
    .catch(() => false)
    .finally(() => (pending = null))
  return pending
}

function parkNow() {
  const active = localStorage.getItem(ACCOUNT_KEY)
  const token = localStorage.getItem(REFRESH_KEY)
  save(read().map((a) => (a.id === active && token ? { ...a, refresh: token } : a)))
  accessToken = null
  localStorage.removeItem(REFRESH_KEY)
  localStorage.removeItem(ACCOUNT_KEY)
  activeAccount.value = null
  signedIn.value = false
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
    parkNow()
    localStorage.setItem(REFRESH_KEY, target.refresh)
    localStorage.setItem(ACCOUNT_KEY, id)
    save(read().map((a) => (a.id === id ? { ...a, refresh: undefined } : a)))
    window.location.assign(where)
  })
}

/** Starts a session that was just signed in to, setting the one in use aside. */
export function signInAs(tokens: Tokens, where = '/'): Promise<void> {
  return exclusive(async () => {
    parkNow()
    setTokens(tokens)
    window.location.assign(where)
  })
}

/**
 * Signs the account in use out; the browser then acts as the account that
 * acted as it, or another one still signed in, if any.
 */
export async function logout() {
  const { refresh_token, leaving } = await exclusive(async () => {
    const token = localStorage.getItem(REFRESH_KEY)
    const active = read().find((a) => a.id === localStorage.getItem(ACCOUNT_KEY))
    clearTokens()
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
