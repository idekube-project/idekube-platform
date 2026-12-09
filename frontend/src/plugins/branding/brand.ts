import type { Paint } from '@/modules/types'

// How the plugin dresses the platform, as it tells the UI.
export interface Brand {
  primary: string
  primary_dark: string
  logo: string
  logo_type?: string
  favicon: string
  favicon_type?: string
  login_background: string
  background: string
}

const PROPERTIES = ['--primary', '--ring', '--sidebar-primary', '--sidebar-ring', '--glow']
const FOREGROUNDS = ['--primary-foreground', '--sidebar-primary-foreground']

const HEX_COLOR = /^#[0-9a-fA-F]{6}$/

/** Reports whether a string is a complete six-digit CSS hex colour (#rrggbb). */
export function isHexColor(value: string): boolean {
  return HEX_COLOR.test(value)
}

// Surface colours from styles/tokens.css (--card and --background) for each theme.
export const LIGHT_SURFACES = ['#ffffff', '#f8fafc'] as const
export const DARK_SURFACES = ['#1c2025', '#111315'] as const
export const MIN_SURFACE_CONTRAST = 4.5

// Text on a colour: white or near black, whichever stands out more.
const DARK_TEXT = '#111315'
const luminance = (hex: string) => {
  const linear = (c: number) => (c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4)
  const [r, g, b] = [1, 3, 5].map((i) => linear(parseInt(hex.slice(i, i + 2), 16) / 255))
  return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!
}

/** WCAG 2.1 contrast ratio between two six-digit hex colours (0 when either is invalid). */
export function contrastRatio(hexA: string, hexB: string): number {
  if (!isHexColor(hexA) || !isHexColor(hexB)) return 0
  const a = luminance(hexA)
  const b = luminance(hexB)
  const [hi, lo] = a >= b ? [a, b] : [b, a]
  return (hi + 0.05) / (lo + 0.05)
}

/** Worst contrast ratio of a colour against a theme's card and page surfaces. */
export function surfaceContrast(hex: string, theme: 'light' | 'dark'): number {
  if (!isHexColor(hex)) return 0
  const surfaces = theme === 'light' ? LIGHT_SURFACES : DARK_SURFACES
  return Math.min(...surfaces.map((surface) => contrastRatio(hex, surface)))
}

export function foreground(hex: string): string {
  if (!isHexColor(hex)) return '#ffffff'
  return contrastRatio(hex, '#ffffff') >= contrastRatio(hex, DARK_TEXT) ? '#ffffff' : DARK_TEXT
}

// The dark theme's colour when none is given: the light one, lightened.
export function lightened(hex: string): string {
  if (!isHexColor(hex)) return ''
  const mix = (i: number) =>
    Math.round(parseInt(hex.slice(i, i + 2), 16) * 0.6 + 255 * 0.4)
      .toString(16)
      .padStart(2, '0')
  return `#${mix(1)}${mix(3)}${mix(5)}`
}

function imageTypeOf(url: string, contentType?: string): string | undefined {
  if (contentType) return contentType
  const path = url.split(/[?#]/, 1)[0]?.toLowerCase() ?? ''
  if (path.endsWith('.svg')) return 'image/svg+xml'
  return undefined
}

/** Resolves the MIME type to advertise on <link rel="icon"> for a brand favicon. */
export function faviconTypeOf(brand: Pick<Brand, 'favicon' | 'favicon_type'>): string | undefined {
  return imageTypeOf(brand.favicon, brand.favicon_type)
}

// What the brand sets on <html> in one theme.
function properties(brand: Brand, colour: string): Record<string, string> {
  const out: Record<string, string> = {}
  if (isHexColor(colour)) {
    for (const p of PROPERTIES) out[p] = colour
    for (const p of FOREGROUNDS) out[p] = foreground(colour)
  }
  if (brand.login_background) out['--login-backdrop'] = `url("${brand.login_background}")`
  // Veiled in the theme's background, so that what is on it stays legible.
  if (brand.background) {
    const veil = 'color-mix(in oklab, var(--background) 86%, transparent)'
    out['--app-backdrop'] = `linear-gradient(${veil}, ${veil}), url("${brand.background}")`
  }
  return out
}

/** How the brand paints the pages. */
export function paint(brand: Brand | undefined): Paint | undefined {
  if (!brand) return undefined
  const favicon = brand.favicon || undefined
  const logo = brand.logo || undefined
  const darkColour = isHexColor(brand.primary_dark) ? brand.primary_dark : lightened(brand.primary)
  return {
    light: properties(brand, brand.primary),
    dark: properties(brand, darkColour),
    favicon,
    faviconType: favicon ? faviconTypeOf(brand) : undefined,
    logo,
    logoType: logo ? imageTypeOf(logo, brand.logo_type) : undefined,
  }
}
