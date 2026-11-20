import { usePreferredDark, useStorage } from '@vueuse/core'
import { computed, watchEffect } from 'vue'

export type Theme = 'system' | 'light' | 'dark'
export const THEMES: Theme[] = ['system', 'light', 'dark']

// The palettes of src/styles/palettes.css; the first is the default.
export const PALETTES = ['idekube'] as const
export type Palette = (typeof PALETTES)[number]

const stored = useStorage<Theme | null>('idekube.theme', null)
const storedPalette = useStorage<Palette | null>('idekube.palette', null)
const prefersDark = usePreferredDark()

export const theme = computed<Theme>({
  get: () => stored.value ?? 'system',
  set: (value) => (stored.value = value === 'system' ? null : value),
})

export const palette = computed<Palette>({
  get: () =>
    storedPalette.value && PALETTES.includes(storedPalette.value)
      ? storedPalette.value
      : PALETTES[0],
  set: (value) => (storedPalette.value = value === PALETTES[0] ? null : value),
})

watchEffect(() => {
  const dark = theme.value === 'system' ? prefersDark.value : theme.value === 'dark'
  document.documentElement.classList.toggle('dark', dark)
  if (palette.value === PALETTES[0]) delete document.documentElement.dataset.palette
  else document.documentElement.dataset.palette = palette.value
})
