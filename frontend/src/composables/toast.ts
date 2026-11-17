import { reactive } from 'vue'

export interface Toast {
  id: number
  tone: 'success' | 'error'
  title: string
  lines: string[]
}

let nextId = 0

export const toasts = reactive<Toast[]>([])

const push = (tone: Toast['tone'], title: string, lines: string[] = []) =>
  toasts.push({ id: nextId++, tone, title, lines })

export const toast = {
  success: (title: string) => push('success', title),
  error: (title: string, lines?: string[]) => push('error', title, lines),
  dismiss: (id: number) => {
    toasts.splice(
      toasts.findIndex((item) => item.id === id),
      1,
    )
  },
}
