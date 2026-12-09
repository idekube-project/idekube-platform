import { shallowRef } from 'vue'
import { onSessionReset } from '@/api/auth'

export type ConfirmTone = 'default' | 'destructive'

export interface ConfirmRequest {
  title: string
  body: string
  action: string
  tone?: ConfirmTone
  /** Optional async work run on confirmation; keeps the dialog open and busy until settled. */
  onConfirm?: () => void | Promise<void>
  resolve: (confirmed: boolean) => void
}

export const confirmRequest = shallowRef<ConfirmRequest>()

// One question is asked at a time: a new one answers the one it replaces
// with no, so that its caller does not wait forever.
export const confirm = (request: Omit<ConfirmRequest, 'resolve'>) =>
  new Promise<boolean>((resolve) => {
    confirmRequest.value?.resolve(false)
    confirmRequest.value = { ...request, resolve }
  })

/** Dismisses any pending confirmation dialog on session reset or sign-out. */
export function resetConfirm() {
  confirmRequest.value?.resolve(false)
  confirmRequest.value = undefined
}

onSessionReset(resetConfirm)
