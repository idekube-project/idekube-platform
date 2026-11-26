import { usePreferredDark, useStorage } from '@vueuse/core'
import { computed, watchEffect } from 'vue'
import type { Paint } from '@/modules/types'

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

export const dark = computed(() =>
  theme.value === 'system' ? prefersDark.value : theme.value === 'dark',
)

watchEffect(() => {
  document.documentElement.classList.toggle('dark', dark.value)
  if (palette.value === PALETTES[0]) delete document.documentElement.dataset.palette
  else document.documentElement.dataset.palette = palette.value
})

// What modules paint the pages with, kept for public/theme.js to paint the
// next visit with before anything is loaded.
const PAINTED = 'idekube.paint'
const DEFAULT_ICON = '/favicon.svg'
// The properties painted, theme.js's among them, to take away what is no
// longer painted.
const painted = new Set<string>()
try {
  const kept = JSON.parse(localStorage.getItem(PAINTED) ?? 'null') as Paint | null
  for (const p of Object.keys({ ...kept?.light, ...kept?.dark })) painted.add(p)
} catch {
  // Nothing kept.
}

/** Paints the pages as the modules say, in the theme in use. */
export function paint(by: Paint | undefined, inDark: boolean) {
  const html = document.documentElement
  const now = (inDark ? by?.dark : by?.light) ?? {}
  for (const p of painted) if (!(p in now)) html.style.removeProperty(p)
  painted.clear()
  for (const [p, v] of Object.entries(now)) {
    html.style.setProperty(p, v)
    painted.add(p)
  }
  const icon = document.querySelector<HTMLLinkElement>('link[rel="icon"]')
  if (icon) {
    icon.href = by?.favicon || DEFAULT_ICON
    const type = by?.favicon ? (by.faviconType ?? '') : 'image/svg+xml'
    if (type) icon.type = type
    else icon.removeAttribute('type')
  }
  try {
    if (by) localStorage.setItem(PAINTED, JSON.stringify(by))
    else localStorage.removeItem(PAINTED)
  } catch {
    // Without storage, the next visit is painted once loaded.
  }
}
