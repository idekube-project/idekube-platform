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

async function rotate(): Promise<boolean> {
  const refresh_token = localStorage.getItem(REFRESH_KEY)
  if (!refresh_token) return false
  const response = await fetch('/v1/auth/refresh', {
    method: 'POST',
    headers: { 'content-type': 'application/json' },
    body: JSON.stringify({ refresh_token }),
  })
  if (response.ok) setTokens(await response.json())
  else if (response.status < 500) clearTokens()
  return response.ok
}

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
