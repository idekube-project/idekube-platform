import { usePreferredDark, useStorage } from '@vueuse/core'
import { computed, readonly, ref, watchEffect } from 'vue'
import {
  brandMarkFaviconUrl,
  isSvgImage,
  peekLogoFavicon,
  readThemePrimaryColors,
  resolveLogoFavicon,
  type ResolvedFavicon,
} from '@/lib/favicon'
import type { Paint } from '@/modules/types'

export type Theme = 'system' | 'light' | 'dark'
export const THEMES: Theme[] = ['system', 'light', 'dark']

// The palettes of src/styles/palettes.css; the first is the default.
export const PALETTES = ['idekube'] as const
export type Palette = (typeof PALETTES)[number]

export interface ActiveFavicon {
  href: string
  type?: string
  source: 'custom' | 'logo' | 'default'
}

interface CachedFaviconEntry {
  href: string
  type?: string
  color?: string
}

interface CachedFavicon {
  logo: string
  shared?: CachedFaviconEntry
  light?: CachedFaviconEntry
  dark?: CachedFaviconEntry
}

type StoredPaint = Paint & { derivedFavicon?: CachedFavicon }

const MAX_STORED_FAVICON_LENGTH = 64 * 1024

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

// What modules paint the pages with, kept for public/theme.js to paint the
// next visit with before anything is loaded.
const PAINTED = 'idekube.paint'
// The properties painted, theme.js's among them, to take away what is no
// longer painted.
const painted = new Set<string>()
let currentPaint: Paint | undefined
let derivedCache: CachedFavicon | undefined
try {
  const kept = JSON.parse(localStorage.getItem(PAINTED) ?? 'null') as StoredPaint | null
  if (kept) {
    for (const p of Object.keys({ ...kept.light, ...kept.dark })) painted.add(p)
    const { derivedFavicon, ...rest } = kept
    currentPaint = rest
    derivedCache = derivedFavicon
  }
} catch {
  // Nothing kept.
}

const activeFaviconState = ref<ActiveFavicon>({
  href: '',
  type: 'image/svg+xml',
  source: 'default',
})
export const activeFavicon = readonly(activeFaviconState)

let faviconToken = 0

function savePaint(by: Paint | undefined) {
  try {
    if (!by) {
      localStorage.removeItem(PAINTED)
      return
    }
    const payload: StoredPaint =
      !by.favicon && by.logo && derivedCache?.logo === by.logo
        ? { ...by, derivedFavicon: derivedCache }
        : by
    localStorage.setItem(PAINTED, JSON.stringify(payload))
  } catch {
    // Without storage, the next visit is painted once loaded.
  }
}

function applyIcon(href: string, type: string | undefined, source: ActiveFavicon['source']) {
  activeFaviconState.value = { href, type, source }
  const icon = document.querySelector<HTMLLinkElement>('link[rel="icon"]')
  if (!icon) return
  if (icon.getAttribute('href') !== href) icon.setAttribute('href', href)
  const nextType = type ?? ''
  if ((icon.getAttribute('type') ?? '') !== nextType) {
    if (nextType) icon.setAttribute('type', nextType)
    else icon.removeAttribute('type')
  }
}

function storedDerivedEntry(
  logo: string,
  inDark: boolean,
  primary: string,
): CachedFaviconEntry | null {
  if (!derivedCache || derivedCache.logo !== logo) return null
  if (derivedCache.shared?.href) return derivedCache.shared
  const entry = inDark ? derivedCache.dark : derivedCache.light
  if (entry?.href && (!entry.color || entry.color === primary)) return entry
  return null
}

function rememberDerived(logo: string, inDark: boolean, resolved: ResolvedFavicon) {
  if (resolved.href.length > MAX_STORED_FAVICON_LENGTH) return
  if (!derivedCache || derivedCache.logo !== logo) derivedCache = { logo }
  if (resolved.themeDependent) {
    delete derivedCache.shared
    derivedCache[inDark ? 'dark' : 'light'] = {
      href: resolved.href,
      type: resolved.type,
      color: resolved.color,
    }
  } else {
    delete derivedCache.light
    delete derivedCache.dark
    derivedCache.shared = { href: resolved.href, type: resolved.type }
  }
  if (currentPaint && !currentPaint.favicon && currentPaint.logo === logo) {
    savePaint(currentPaint)
  }
}

function syncFavicon(by: Paint | undefined, inDark: boolean) {
  const token = ++faviconToken

  if (by?.favicon) {
    applyIcon(by.favicon, by.faviconType, 'custom')
    return
  }

  const { primary, primaryForeground } = readThemePrimaryColors(inDark)

  if (by?.logo) {
    const logo = by.logo
    const logoType = by.logoType ?? (isSvgImage(logo) ? 'image/svg+xml' : undefined)
    const memCached = peekLogoFavicon(logo, logoType, primary)
    if (memCached) {
      applyIcon(memCached.href, memCached.type, 'logo')
      rememberDerived(logo, inDark, memCached)
      return
    }

    const persisted = storedDerivedEntry(logo, inDark, primary)
    if (persisted) applyIcon(persisted.href, persisted.type, 'logo')
    else applyIcon(logo, logoType, 'logo')

    void resolveLogoFavicon(logo, logoType, primary).then((resolved) => {
      if (token !== faviconToken) return
      applyIcon(resolved.href, resolved.type, 'logo')
      if (resolved.href !== logo || isSvgImage(logo, logoType)) {
        rememberDerived(logo, inDark, resolved)
      }
    })
    return
  }

  applyIcon(brandMarkFaviconUrl(primary, primaryForeground), 'image/svg+xml', 'default')
}

function applyDom(by: Paint | undefined, inDark: boolean) {
  const html = document.documentElement
  const now = (inDark ? by?.dark : by?.light) ?? {}
  for (const p of painted) if (!(p in now)) html.style.removeProperty(p)
  painted.clear()
  for (const [p, v] of Object.entries(now)) {
    html.style.setProperty(p, v)
    painted.add(p)
  }
  syncFavicon(by, inDark)
}

watchEffect(() => {
  document.documentElement.classList.toggle('dark', dark.value)
  if (palette.value === PALETTES[0]) delete document.documentElement.dataset.palette
  else document.documentElement.dataset.palette = palette.value
  applyDom(currentPaint, dark.value)
})

/** Paints the pages as the modules say, in the theme in use. */
export function paint(by: Paint | undefined, inDark: boolean) {
  currentPaint = by
  if (!by?.logo || (derivedCache && derivedCache.logo !== by.logo)) {
    derivedCache = undefined
  }
  applyDom(by, inDark)
  savePaint(by)
}
