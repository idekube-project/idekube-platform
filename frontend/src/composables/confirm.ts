import { shallowRef } from 'vue'

export interface ConfirmRequest {
  title: string
  body: string
  action: string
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
