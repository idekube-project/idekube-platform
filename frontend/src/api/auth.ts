import { ref } from 'vue'
import type { components } from './schema'

type Tokens = components['schemas']['Tokens']

const REFRESH_KEY = 'idekube.refresh'

let accessToken: string | null = null
let pending: Promise<boolean> | null = null

export const signedIn = ref(false)

export const getAccessToken = () => accessToken

export function setTokens(tokens: Tokens) {
  accessToken = tokens.access_token
  localStorage.setItem(REFRESH_KEY, tokens.refresh_token)
  signedIn.value = true
}

export function clearTokens() {
  accessToken = null
  localStorage.removeItem(REFRESH_KEY)
  signedIn.value = false
}

// The lock makes the rotation single-flight across tabs too; it only exists in secure contexts.
const exclusive = <T>(run: () => Promise<T>): Promise<T> =>
  navigator.locks ? (navigator.locks.request(REFRESH_KEY, run) as Promise<T>) : run()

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

// Another tab signing out ends this tab's session too.
window.addEventListener('storage', (event) => {
  if ((event.key === REFRESH_KEY || event.key === null) && !localStorage.getItem(REFRESH_KEY)) {
    accessToken = null
    signedIn.value = false
  }
})

export function refresh(): Promise<boolean> {
  pending ??= exclusive(rotate)
    .catch(() => false)
    .finally(() => (pending = null))
  return pending
}

export async function logout() {
  const refresh_token = localStorage.getItem(REFRESH_KEY)
  clearTokens()
  if (refresh_token)
    await fetch('/v1/auth/logout', {
      method: 'POST',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ refresh_token }),
    }).catch(() => undefined)
}
