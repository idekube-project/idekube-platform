import { shallowRef } from 'vue'

export interface ConfirmRequest {
  title: string
  body: string
  action: string
  resolve: (confirmed: boolean) => void
}

export const confirmRequest = shallowRef<ConfirmRequest>()

export const confirm = (request: Omit<ConfirmRequest, 'resolve'>) =>
  new Promise<boolean>((resolve) => {
    confirmRequest.value = { ...request, resolve }
  })
