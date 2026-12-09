import { shallowRef } from 'vue'
import { onSessionReset } from '@/api/auth'
import { ApiError } from '@/api/client'

export interface ReauthRequest {
  resolve: (confirmed: boolean) => void
}

export class ReauthCancelledError extends Error {
  readonly cancelled = true

  constructor() {
    super('Re-authentication cancelled')
    this.name = 'ReauthCancelledError'
  }
}

export const isReauthCancelled = (error: unknown): boolean =>
  error instanceof ReauthCancelledError ||
  (typeof error === 'object' &&
    error !== null &&
    (error as { cancelled?: unknown }).cancelled === true)

export const reauthRequest = shallowRef<ReauthRequest>()

/** Asks who the user is again; true once they confirmed it. */
export const reauthenticate = () =>
  new Promise<boolean>((resolve) => {
    reauthRequest.value?.resolve(false)
    reauthRequest.value = { resolve }
  })

/** Dismisses any pending re-authentication dialog on session reset or sign-out. */
export function resetReauth() {
  reauthRequest.value?.resolve(false)
  reauthRequest.value = undefined
}

onSessionReset(resetReauth)

/**
 * Runs what makes another way in, e.g. an API token: when the platform asks
 * who the user is again first, asks them, then runs it once more.
 */
export async function reauthenticated<T>(run: () => Promise<T>): Promise<T> {
  try {
    return await run()
  } catch (error) {
    if (!(error instanceof ApiError) || error.code !== 'reauth_required') throw error
    if (!(await reauthenticate())) throw new ReauthCancelledError()
    return run()
  }
}
