import { api } from '@/api/client'

export const FAVICON_SIZE = 64
export const DEFAULT_LIGHT_PRIMARY = '#26707f'
export const DEFAULT_LIGHT_FOREGROUND = '#ffffff'
export const DEFAULT_DARK_PRIMARY = '#4fb3c4'
export const DEFAULT_DARK_FOREGROUND = '#111315'

export type BrandingImageName = 'logo' | 'favicon' | 'login_background' | 'background'

export interface DrawRect {
  x: number
  y: number
  width: number
  height: number
}

export interface ResolvedFavicon {
  href: string
  type?: string
  /** True when the rendered icon depends on the active theme's primary colour (e.g. currentColor SVG). */
  themeDependent?: boolean
  /** The primary colour applied when themeDependent is true. */
  color?: string
}

export interface LogoFaviconDeps {
  loadSvgText?: (url: string) => Promise<string | null>
  renderRaster?: (url: string, size: number) => Promise<string | null>
}

const BRANDING_IMAGE_RE =
  /\/v1\/branding\/images\/(logo|favicon|login_background|background)(?:[?#]|$)/
const MAX_CACHE_ENTRIES = 8

const rasterCache = new Map<string, string>()
const rasterPending = new Map<string, Promise<string | null>>()
const svgCache = new Map<string, string>()
const svgPending = new Map<string, Promise<string | null>>()

function cacheSet<V>(cache: Map<string, V>, key: string, value: V) {
  if (cache.has(key)) cache.delete(key)
  cache.set(key, value)
  while (cache.size > MAX_CACHE_ENTRIES) {
    const oldest = cache.keys().next().value
    if (oldest !== undefined) cache.delete(oldest)
  }
}

export function clearFaviconCache() {
  rasterCache.clear()
  rasterPending.clear()
  svgCache.clear()
  svgPending.clear()
}

function escapeXmlAttr(value: string): string {
  return value
    .replaceAll('&', '&amp;')
    .replaceAll('"', '&quot;')
    .replaceAll("'", '&#39;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
}

/** Builds the default BrandMark hexagon SVG with explicit theme colours. */
export function brandMarkSvg(primary: string, primaryForeground: string): string {
  const bg = escapeXmlAttr(primary.trim() || DEFAULT_LIGHT_PRIMARY)
  const fg = escapeXmlAttr(primaryForeground.trim() || DEFAULT_LIGHT_FOREGROUND)
  return (
    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 48 48">` +
    `<path d="M24 4 41.32 14v20L24 44 6.68 34V14Z" fill="${bg}" stroke="${bg}" stroke-width="6" stroke-linejoin="round"/>` +
    `<path d="M14 17l7 7-7 7M25 31h9" fill="none" stroke="${fg}" stroke-width="4" stroke-linecap="round" stroke-linejoin="round"/>` +
    `</svg>`
  )
}

export function svgToDataUrl(svg: string): string {
  return `data:image/svg+xml,${encodeURIComponent(svg)}`
}

export function brandMarkFaviconUrl(primary: string, primaryForeground: string): string {
  return svgToDataUrl(brandMarkSvg(primary, primaryForeground))
}

/** Reads the active theme's --primary and --primary-foreground tokens with palette defaults. */
export function readThemePrimaryColors(
  inDark: boolean,
  root: HTMLElement | null = typeof document !== 'undefined' ? document.documentElement : null,
): { primary: string; primaryForeground: string } {
  const fallbackPrimary = inDark ? DEFAULT_DARK_PRIMARY : DEFAULT_LIGHT_PRIMARY
  const fallbackForeground = inDark ? DEFAULT_DARK_FOREGROUND : DEFAULT_LIGHT_FOREGROUND
  if (!root) return { primary: fallbackPrimary, primaryForeground: fallbackForeground }

  let primary = root.style.getPropertyValue('--primary').trim()
  let primaryForeground = root.style.getPropertyValue('--primary-foreground').trim()
  if ((!primary || !primaryForeground) && root.classList.contains('dark') === inDark) {
    const computed = typeof getComputedStyle === 'function' ? getComputedStyle(root) : null
    if (!primary) primary = computed?.getPropertyValue('--primary').trim() ?? ''
    if (!primaryForeground) {
      primaryForeground = computed?.getPropertyValue('--primary-foreground').trim() ?? ''
    }
  }
  return {
    primary: primary || fallbackPrimary,
    primaryForeground: primaryForeground || fallbackForeground,
  }
}

export function isSvgImage(url: string, contentType?: string): boolean {
  if (contentType) return contentType.toLowerCase().split(';', 1)[0]?.trim() === 'image/svg+xml'
  if (url.toLowerCase().startsWith('data:image/svg+xml')) return true
  const path = url.split(/[?#]/, 1)[0]?.toLowerCase() ?? ''
  return path.endsWith('.svg')
}

export function svgUsesCurrentColor(svg: string): boolean {
  return /\bcurrentcolor\b/i.test(svg)
}

/** Applies a theme colour onto the root <svg> so inherited currentColor values adapt to the active theme. */
export function applySvgThemeColor(svg: string, color: string): string {
  const safe = escapeXmlAttr(color.trim())
  if (!safe) return svg
  return svg.replace(
    /<svg(?=[\s/>])((?:[^>"']|"[^"]*"|'[^']*')*)(\/?)>/i,
    (_, rawAttrs: string, selfClose: string) => {
      let attrs = rawAttrs
      if (!/(?:^|\s)xmlns\s*=/i.test(attrs)) {
        attrs = ` xmlns="http://www.w3.org/2000/svg"${attrs}`
      }
      attrs = attrs.replace(/(^|\s)(color\s*=\s*)(["'])\s*currentcolor\s*\3/gi, `$1$2$3${safe}$3`)
      attrs = attrs.replace(
        /(^|\s)(style\s*=\s*)(["'])((?:(?!\3).)*)\3/gi,
        (_, lead: string, prefix: string, quote: string, styleBody: string) =>
          `${lead}${prefix}${quote}${styleBody.replace(/(^|[;\s])(color\s*:\s*)currentcolor\b/gi, `$1$2${safe}`)}${quote}`,
      )
      if (!/(?:^|\s)color\s*=/i.test(attrs)) {
        attrs = `${attrs} color="${safe}"`
      }
      return `<svg${attrs}${selfClose}>`
    },
  )
}

/** Extracts the same-origin API path for a branding image URL (including CDN-prefixed URLs). */
export function parseBrandingImageUrl(
  url: string,
): { name: BrandingImageName; version?: string; path: string } | null {
  const match = url.match(BRANDING_IMAGE_RE)
  if (!match) return null
  const name = match[1] as BrandingImageName
  let version: string | undefined
  const queryStart = url.indexOf('?')
  if (queryStart >= 0) {
    const hashStart = url.indexOf('#', queryStart)
    const query = hashStart >= 0 ? url.slice(queryStart + 1, hashStart) : url.slice(queryStart + 1)
    version = new URLSearchParams(query).get('v') ?? undefined
  }
  const path = version
    ? `/v1/branding/images/${name}?v=${encodeURIComponent(version)}`
    : `/v1/branding/images/${name}`
  return { name, version, path }
}

/** Computes centered object-contain placement inside a square canvas of `size`. */
export function containRect(srcW: number, srcH: number, size: number): DrawRect {
  if (srcW <= 0 || srcH <= 0 || size <= 0) return { x: 0, y: 0, width: size, height: size }
  const scale = Math.min(size / srcW, size / srcH)
  const width = srcW * scale
  const height = srcH * scale
  return {
    x: (size - width) / 2,
    y: (size - height) / 2,
    width,
    height,
  }
}

/** Downscales a loaded image onto a square PNG canvas with object-contain framing. */
export function downscaleImageToPng(
  source: CanvasImageSource,
  srcW: number,
  srcH: number,
  size = FAVICON_SIZE,
): string | null {
  if (typeof document === 'undefined' || srcW <= 0 || srcH <= 0 || size <= 0) return null
  try {
    const canvas = document.createElement('canvas')
    canvas.width = size
    canvas.height = size
    const ctx = canvas.getContext('2d')
    if (!ctx) return null

    const rect = containRect(srcW, srcH, size)
    let current: CanvasImageSource = source
    let curW = srcW
    let curH = srcH
    // Progressive 2x halving keeps large raster logos crisp at favicon dimensions.
    while (curW > rect.width * 2 && curH > rect.height * 2) {
      const nextW = Math.max(1, Math.round(curW / 2))
      const nextH = Math.max(1, Math.round(curH / 2))
      const step = document.createElement('canvas')
      step.width = nextW
      step.height = nextH
      const stepCtx = step.getContext('2d')
      if (!stepCtx) break
      stepCtx.imageSmoothingEnabled = true
      stepCtx.imageSmoothingQuality = 'high'
      stepCtx.drawImage(current, 0, 0, curW, curH, 0, 0, nextW, nextH)
      current = step
      curW = nextW
      curH = nextH
    }

    ctx.clearRect(0, 0, size, size)
    ctx.imageSmoothingEnabled = true
    ctx.imageSmoothingQuality = 'high'
    ctx.drawImage(current, 0, 0, curW, curH, rect.x, rect.y, rect.width, rect.height)
    const dataUrl = canvas.toDataURL('image/png')
    return dataUrl.startsWith('data:image/png') ? dataUrl : null
  } catch {
    return null
  }
}

function decodeSvgDataUrl(url: string): string | null {
  const match = url.match(/^data:image\/svg\+xml(;base64)?,(.*)$/is)
  if (!match) return null
  try {
    return match[1] ? atob(match[2]!) : decodeURIComponent(match[2]!)
  } catch {
    return null
  }
}

async function defaultLoadSvgText(url: string): Promise<string | null> {
  if (url.toLowerCase().startsWith('data:')) return decodeSvgDataUrl(url)
  const parsed = parseBrandingImageUrl(url)
  if (!parsed) return null
  try {
    const { data, response } = await api.GET('/v1/branding/images/{name}', {
      params: {
        path: { name: parsed.name },
        query: parsed.version ? { v: parsed.version } : undefined,
      },
      parseAs: 'text',
    })
    if (!response.ok || typeof data !== 'string') return null
    return data
  } catch {
    return null
  }
}

function loadImage(src: string, crossOrigin?: string): Promise<HTMLImageElement> {
  return new Promise((resolve, reject) => {
    const img = new Image()
    if (crossOrigin) img.crossOrigin = crossOrigin
    img.decoding = 'async'
    img.onload = () => resolve(img)
    img.onerror = () => reject(new Error('image load failed'))
    img.src = src
  })
}

async function defaultRenderRaster(url: string, size: number): Promise<string | null> {
  if (typeof Image === 'undefined' || typeof document === 'undefined') return null
  const candidates: Array<{ src: string; crossOrigin?: string }> = [
    { src: url, crossOrigin: 'anonymous' },
  ]
  const parsed = parseBrandingImageUrl(url)
  if (parsed && parsed.path !== url) {
    candidates.push({ src: parsed.path })
  }
  for (const candidate of candidates) {
    try {
      const img = await loadImage(candidate.src, candidate.crossOrigin)
      const srcW = img.naturalWidth || img.width
      const srcH = img.naturalHeight || img.height
      const dataUrl = downscaleImageToPng(img, srcW, srcH, size)
      if (dataUrl) return dataUrl
    } catch {
      // Try next candidate or fall back to the original logo URL.
    }
  }
  return null
}

/** Synchronously returns a cached logo-derived favicon when available. */
export function peekLogoFavicon(
  logoUrl: string,
  logoType: string | undefined,
  primary: string,
): ResolvedFavicon | null {
  if (isSvgImage(logoUrl, logoType)) {
    const svg = svgCache.get(logoUrl)
    if (svg === undefined) return null
    if (svgUsesCurrentColor(svg)) {
      return {
        href: svgToDataUrl(applySvgThemeColor(svg, primary)),
        type: 'image/svg+xml',
        themeDependent: true,
        color: primary,
      }
    }
    return { href: logoUrl, type: 'image/svg+xml', themeDependent: false }
  }
  const png = rasterCache.get(logoUrl)
  if (!png) return null
  return { href: png, type: 'image/png', themeDependent: false }
}

/** Derives a favicon from a custom logo: 64x64 PNG for rasters, themed or direct vector for SVGs. */
export async function resolveLogoFavicon(
  logoUrl: string,
  logoType: string | undefined,
  primary: string,
  deps?: LogoFaviconDeps,
): Promise<ResolvedFavicon> {
  const cached = peekLogoFavicon(logoUrl, logoType, primary)
  if (cached) return cached

  if (isSvgImage(logoUrl, logoType)) {
    const loader = deps?.loadSvgText ?? defaultLoadSvgText
    let pending = svgPending.get(logoUrl)
    if (!pending) {
      pending = loader(logoUrl).finally(() => svgPending.delete(logoUrl))
      svgPending.set(logoUrl, pending)
    }
    const svg = await pending
    if (svg !== null) cacheSet(svgCache, logoUrl, svg)
    if (svg && svgUsesCurrentColor(svg)) {
      return {
        href: svgToDataUrl(applySvgThemeColor(svg, primary)),
        type: 'image/svg+xml',
        themeDependent: true,
        color: primary,
      }
    }
    return { href: logoUrl, type: 'image/svg+xml', themeDependent: false }
  }

  const renderer = deps?.renderRaster ?? defaultRenderRaster
  let pending = rasterPending.get(logoUrl)
  if (!pending) {
    pending = renderer(logoUrl, FAVICON_SIZE).finally(() => rasterPending.delete(logoUrl))
    rasterPending.set(logoUrl, pending)
  }
  const png = await pending
  if (png) {
    cacheSet(rasterCache, logoUrl, png)
    return { href: png, type: 'image/png', themeDependent: false }
  }
  return { href: logoUrl, type: logoType, themeDependent: false }
}
