import { usePreferredDark, useStorage } from '@vueuse/core'
import { computed, watchEffect } from 'vue'

export type Theme = 'system' | 'light' | 'dark'
export const THEMES: Theme[] = ['system', 'light', 'dark']

const stored = useStorage<Theme | null>('idekube.theme', null)
const prefersDark = usePreferredDark()

export const theme = computed<Theme>({
  get: () => stored.value ?? 'system',
  set: (value) => (stored.value = value === 'system' ? null : value),
})

watchEffect(() => {
  const dark = theme.value === 'system' ? prefersDark.value : theme.value === 'dark'
  document.documentElement.classList.toggle('dark', dark)
})
