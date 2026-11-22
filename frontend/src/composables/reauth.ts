import { shallowRef } from 'vue'
import { ApiError } from '@/api/client'

export interface ReauthRequest {
  resolve: (confirmed: boolean) => void
}

export const reauthRequest = shallowRef<ReauthRequest>()

/** Asks who the user is again; true once they confirmed it. */
export const reauthenticate = () =>
  new Promise<boolean>((resolve) => {
    reauthRequest.value?.resolve(false)
    reauthRequest.value = { resolve }
  })

/**
 * Runs what makes another way in, e.g. an API token: when the platform asks
 * who the user is again first, asks them, then runs it once more.
 */
export async function reauthenticated<T>(run: () => Promise<T>): Promise<T> {
  try {
    return await run()
  } catch (error) {
    if (!(error instanceof ApiError) || error.code !== 'reauth_required') throw error
    if (!(await reauthenticate())) throw error
    return run()
  }
}
