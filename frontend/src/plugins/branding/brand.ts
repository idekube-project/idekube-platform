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

// Text on a colour: white or near black, whichever stands out more.
const DARK_TEXT = '#111315'
const luminance = (hex: string) => {
  const linear = (c: number) => (c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4)
  const [r, g, b] = [1, 3, 5].map((i) => linear(parseInt(hex.slice(i, i + 2), 16) / 255))
  return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!
}
export function foreground(hex: string): string {
  const l = luminance(hex)
  return 1.05 / (l + 0.05) >= (l + 0.05) / (luminance(DARK_TEXT) + 0.05) ? '#ffffff' : DARK_TEXT
}

// The dark theme's colour when none is given: the light one, lightened.
export function lightened(hex: string): string {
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
  if (colour) {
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
  return {
    light: properties(brand, brand.primary),
    dark: properties(brand, brand.primary_dark || (brand.primary && lightened(brand.primary))),
    favicon,
    faviconType: favicon ? faviconTypeOf(brand) : undefined,
    logo,
    logoType: logo ? imageTypeOf(logo, brand.logo_type) : undefined,
  }
}
