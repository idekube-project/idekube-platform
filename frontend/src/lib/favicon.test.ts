// @vitest-environment jsdom
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { beforeEach, describe, expect, test, vi } from 'vitest'
import {
  DEFAULT_DARK_FOREGROUND,
  DEFAULT_DARK_PRIMARY,
  DEFAULT_LIGHT_FOREGROUND,
  DEFAULT_LIGHT_PRIMARY,
  FAVICON_SIZE,
  applySvgThemeColor,
  brandMarkFaviconUrl,
  brandMarkSvg,
  clearFaviconCache,
  containRect,
  downscaleImageToPng,
  isSvgImage,
  parseBrandingImageUrl,
  peekLogoFavicon,
  readThemePrimaryColors,
  resolveLogoFavicon,
  svgUsesCurrentColor,
} from './favicon'

beforeEach(() => {
  clearFaviconCache()
  document.documentElement.className = ''
  document.documentElement.removeAttribute('style')
  document.documentElement.removeAttribute('data-palette')
  localStorage.clear()
})

describe('BrandMark SVG synthesis', () => {
  test('generates theme-coloured BrandMark SVG data URL and escapes attribute characters', () => {
    const svg = brandMarkSvg('#aa3300', '#ffffff')
    expect(svg).toContain('fill="#aa3300" stroke="#aa3300"')
    expect(svg).toContain('stroke="#ffffff"')
    expect(svg).toContain('viewBox="0 0 48 48"')

    const url = brandMarkFaviconUrl('#aa3300', '#ffffff')
    expect(url.startsWith('data:image/svg+xml,')).toBe(true)
    expect(decodeURIComponent(url.slice('data:image/svg+xml,'.length))).toBe(svg)

    const escaped = brandMarkSvg('red" onclick="x', '<fg>')
    expect(escaped).toContain('fill="red&quot; onclick=&quot;x"')
    expect(escaped).toContain('stroke="&lt;fg&gt;"')
  })

  test('reads active primary colours from inline styles, computed palette tokens, and defaults', () => {
    expect(readThemePrimaryColors(false)).toEqual({
      primary: DEFAULT_LIGHT_PRIMARY,
      primaryForeground: DEFAULT_LIGHT_FOREGROUND,
    })
    expect(readThemePrimaryColors(true)).toEqual({
      primary: DEFAULT_DARK_PRIMARY,
      primaryForeground: DEFAULT_DARK_FOREGROUND,
    })

    // Computed CSS custom property (e.g. from palettes.css) when dark class matches.
    const style = document.createElement('style')
    style.textContent = ':root { --primary: #115599; --primary-foreground: #f8fafc; }'
    document.head.appendChild(style)
    try {
      expect(readThemePrimaryColors(false)).toEqual({
        primary: '#115599',
        primaryForeground: '#f8fafc',
      })
      // Inline brand overrides beat palette tokens.
      document.documentElement.style.setProperty('--primary', '#aa3300')
      document.documentElement.style.setProperty('--primary-foreground', '#ffffff')
      expect(readThemePrimaryColors(false)).toEqual({
        primary: '#aa3300',
        primaryForeground: '#ffffff',
      })
    } finally {
      style.remove()
    }
  })
})

describe('SVG logo theme colouring and detection', () => {
  test('detects SVG images by MIME type, data URI or .svg path', () => {
    expect(isSvgImage('/v1/branding/images/logo?v=1', 'image/svg+xml')).toBe(true)
    expect(isSvgImage('/v1/branding/images/logo?v=1', 'image/svg+xml; charset=utf-8')).toBe(true)
    expect(isSvgImage('/v1/branding/images/logo?v=1', 'image/png')).toBe(false)
    expect(isSvgImage('https://cdn.example.com/mark.svg?v=1')).toBe(true)
    expect(isSvgImage('data:image/svg+xml,<svg/>')).toBe(true)
    expect(isSvgImage('/v1/branding/images/logo?v=1')).toBe(false)
  })

  test('applies theme primary colour to currentColor SVGs without corrupting stop-color', () => {
    const icon =
      '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor"><path d="M2 2h20"/></svg>'
    expect(svgUsesCurrentColor(icon)).toBe(true)

    const tinted = applySvgThemeColor(icon, '#7c3aed')
    expect(tinted).toContain('xmlns="http://www.w3.org/2000/svg"')
    expect(tinted).toContain('color="#7c3aed"')

    const styled =
      '<svg xmlns="http://www.w3.org/2000/svg" color="currentColor" style="stop-color: currentColor; color: currentColor; fill: currentColor"><rect width="10" height="10"/></svg>'
    const tintedStyled = applySvgThemeColor(styled, '#4fb3c4')
    expect(tintedStyled).toContain('color="#4fb3c4"')
    expect(tintedStyled).toContain('stop-color: currentColor; color: #4fb3c4; fill: currentColor')
  })

  test('extracts same-origin branding image paths including CDN-prefixed URLs', () => {
    expect(parseBrandingImageUrl('/v1/branding/images/logo?v=abc123')).toEqual({
      name: 'logo',
      version: 'abc123',
      path: '/v1/branding/images/logo?v=abc123',
    })
    expect(
      parseBrandingImageUrl('https://cdn.example.com/assets/v1/branding/images/logo?v=abc123'),
    ).toEqual({
      name: 'logo',
      version: 'abc123',
      path: '/v1/branding/images/logo?v=abc123',
    })
    expect(parseBrandingImageUrl('https://cdn.example.com/custom.png')).toBeNull()
  })
})

describe('Raster logo downscaling and caching', () => {
  test('containRect preserves aspect ratio centered inside target square', () => {
    expect(containRect(512, 512, 64)).toEqual({ x: 0, y: 0, width: 64, height: 64 })
    expect(containRect(200, 100, 64)).toEqual({ x: 0, y: 16, width: 64, height: 32 })
    expect(containRect(100, 200, 64)).toEqual({ x: 16, y: 0, width: 32, height: 64 })
    expect(containRect(16, 16, 64)).toEqual({ x: 0, y: 0, width: 64, height: 64 })
  })

  test('downscaleImageToPng halves large images progressively and handles missing canvas gracefully', () => {
    const origCreateElement = document.createElement.bind(document)
    const missingCtxSpy = vi.spyOn(document, 'createElement').mockImplementation(((tag: string) => {
      if (tag !== 'canvas') return origCreateElement(tag)
      return { width: 0, height: 0, getContext: () => null } as unknown as HTMLCanvasElement
    }) as typeof document.createElement)
    expect(downscaleImageToPng({} as CanvasImageSource, 512, 512, 64)).toBeNull()
    missingCtxSpy.mockRestore()

    const draws: Array<{
      width: number
      height: number
      dx: number
      dy: number
      dw: number
      dh: number
    }> = []
    vi.spyOn(document, 'createElement').mockImplementation(((tag: string) => {
      if (tag !== 'canvas') return origCreateElement(tag)
      const stub = {
        width: 0,
        height: 0,
        getContext: () => ({
          imageSmoothingEnabled: false,
          imageSmoothingQuality: 'low',
          clearRect: vi.fn(),
          drawImage: (
            _src: unknown,
            _sx: number,
            _sy: number,
            _sw: number,
            _sh: number,
            dx: number,
            dy: number,
            dw: number,
            dh: number,
          ) => {
            draws.push({ width: stub.width, height: stub.height, dx, dy, dw, dh })
          },
        }),
        toDataURL: () => 'data:image/png;base64,scaled64',
      }
      return stub as unknown as HTMLCanvasElement
    }) as typeof document.createElement)

    try {
      const png = downscaleImageToPng({} as CanvasImageSource, 512, 256, FAVICON_SIZE)
      expect(png).toBe('data:image/png;base64,scaled64')
      // 512x256 -> 256x128 -> 128x64 -> final 64x64 canvas with (0, 16, 64, 32) contain rect.
      expect(draws).toEqual([
        { width: 256, height: 128, dx: 0, dy: 0, dw: 256, dh: 128 },
        { width: 128, height: 64, dx: 0, dy: 0, dw: 128, dh: 64 },
        { width: 64, height: 64, dx: 0, dy: 16, dw: 64, dh: 32 },
      ])
    } finally {
      vi.restoreAllMocks()
    }
  })

  test('falls back to same-origin branding route when CDN image fails CORS canvas rendering', async () => {
    const attempts: Array<{ src: string; crossOrigin?: string }> = []
    class FakeImage {
      crossOrigin = ''
      decoding = ''
      naturalWidth = 128
      naturalHeight = 128
      onload: (() => void) | null = null
      onerror: (() => void) | null = null
      set src(value: string) {
        attempts.push({ src: value, crossOrigin: this.crossOrigin || undefined })
        queueMicrotask(() => {
          if (value.startsWith('https://cdn.example.com')) this.onerror?.()
          else this.onload?.()
        })
      }
    }
    const origImage = globalThis.Image
    const origCreateElement = document.createElement.bind(document)
    vi.stubGlobal('Image', FakeImage)
    vi.spyOn(document, 'createElement').mockImplementation(((tag: string) => {
      if (tag !== 'canvas') return origCreateElement(tag)
      return {
        width: 0,
        height: 0,
        getContext: () => ({
          imageSmoothingEnabled: false,
          imageSmoothingQuality: 'low',
          clearRect: vi.fn(),
          drawImage: vi.fn(),
        }),
        toDataURL: () => 'data:image/png;base64,sameorigin64',
      } as unknown as HTMLCanvasElement
    }) as typeof document.createElement)

    try {
      const resolved = await resolveLogoFavicon(
        'https://cdn.example.com/v1/branding/images/logo?v=cdn1',
        'image/png',
        '#26707f',
      )
      expect(attempts).toEqual([
        { src: 'https://cdn.example.com/v1/branding/images/logo?v=cdn1', crossOrigin: 'anonymous' },
        { src: '/v1/branding/images/logo?v=cdn1', crossOrigin: undefined },
      ])
      expect(resolved).toEqual({
        href: 'data:image/png;base64,sameorigin64',
        type: 'image/png',
        themeDependent: false,
      })
    } finally {
      vi.stubGlobal('Image', origImage)
      vi.restoreAllMocks()
    }
  })

  test('caches raster downscale across theme changes and falls back to logo URL on failure', async () => {
    const renderRaster = vi.fn(async () => 'data:image/png;base64,downscaled')
    const url = 'https://cdn.example.com/v1/branding/images/logo?v=raster1'

    const first = await resolveLogoFavicon(url, 'image/png', '#26707f', { renderRaster })
    expect(first).toEqual({
      href: 'data:image/png;base64,downscaled',
      type: 'image/png',
      themeDependent: false,
    })

    // Theme switch hits cache synchronously without re-rendering.
    const second = await resolveLogoFavicon(url, 'image/png', '#4fb3c4', { renderRaster })
    expect(second).toEqual(first)
    expect(peekLogoFavicon(url, 'image/png', '#4fb3c4')).toEqual(first)
    expect(renderRaster).toHaveBeenCalledTimes(1)

    // Canvas failure falls back gracefully to the original logo URL.
    const failed = await resolveLogoFavicon(
      '/v1/branding/images/logo?v=broken',
      'image/png',
      '#26707f',
      {
        renderRaster: async () => null,
      },
    )
    expect(failed).toEqual({
      href: '/v1/branding/images/logo?v=broken',
      type: 'image/png',
      themeDependent: false,
    })
  })

  test('re-tints cached currentColor SVG on theme change and serves static SVG directly', async () => {
    const currentColorSvg =
      '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path d="M0 0h24v24H0z" fill="currentColor"/></svg>'
    const loadSvgText = vi.fn(async () => currentColorSvg)
    const themedUrl = '/v1/branding/images/logo?v=svg-current'

    const light = await resolveLogoFavicon(themedUrl, 'image/svg+xml', '#26707f', { loadSvgText })
    expect(light.type).toBe('image/svg+xml')
    expect(light.themeDependent).toBe(true)
    expect(light.color).toBe('#26707f')
    expect(decodeURIComponent(light.href)).toContain('color="#26707f"')

    // Theme change re-tints from cache without another network fetch.
    const dark = await resolveLogoFavicon(themedUrl, 'image/svg+xml', '#4fb3c4', { loadSvgText })
    expect(dark.themeDependent).toBe(true)
    expect(dark.color).toBe('#4fb3c4')
    expect(decodeURIComponent(dark.href)).toContain('color="#4fb3c4"')
    expect(loadSvgText).toHaveBeenCalledTimes(1)

    // Static SVG without currentColor uses the vector URL directly.
    const staticLoader = vi.fn(
      async () =>
        '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><circle cx="12" cy="12" r="10" fill="#ff0000"/></svg>',
    )
    const staticUrl = '/v1/branding/images/logo?v=svg-static'
    const direct = await resolveLogoFavicon(staticUrl, 'image/svg+xml', '#26707f', {
      loadSvgText: staticLoader,
    })
    expect(direct).toEqual({
      href: staticUrl,
      type: 'image/svg+xml',
      themeDependent: false,
    })
  })
})

describe('public/theme.js pre-paint favicon sync', () => {
  const themeScript = readFileSync(resolve(process.cwd(), 'public/theme.js'), 'utf8')

  function runPrePaint(prefersDark = false) {
    Object.defineProperty(window, 'matchMedia', {
      writable: true,
      value: () => ({
        matches: prefersDark,
        media: '',
        addEventListener: () => {},
        removeEventListener: () => {},
      }),
    })
    new Function(themeScript)()
  }

  test('pre-paints theme-coloured BrandMark, cached derived logo, and custom favicon without flash', () => {
    const link = document.createElement('link')
    link.rel = 'icon'
    link.href = '/favicon.svg'
    document.head.appendChild(link)

    try {
      // 1. Default dark theme with no idekube.paint -> dark BrandMark SVG.
      localStorage.setItem('idekube.theme', 'dark')
      runPrePaint(false)
      expect(link.getAttribute('type')).toBe('image/svg+xml')
      expect(decodeURIComponent(link.getAttribute('href') ?? '')).toContain(
        `fill="${DEFAULT_DARK_PRIMARY}"`,
      )

      // 2. Brand primary colour without custom logo/favicon -> brand-coloured BrandMark SVG.
      localStorage.setItem('idekube.theme', 'light')
      localStorage.setItem(
        'idekube.paint',
        JSON.stringify({
          light: { '--primary': '#aa3300', '--primary-foreground': '#ffffff' },
          dark: { '--primary': '#cc8566', '--primary-foreground': '#111315' },
        }),
      )
      runPrePaint(false)
      expect(decodeURIComponent(link.getAttribute('href') ?? '')).toContain('fill="#aa3300"')

      // 3. Logo without custom favicon uses cached 64x64 PNG data URL immediately.
      localStorage.setItem(
        'idekube.paint',
        JSON.stringify({
          light: {},
          dark: {},
          logo: '/v1/branding/images/logo?v=1',
          logoType: 'image/png',
          derivedFavicon: {
            logo: '/v1/branding/images/logo?v=1',
            shared: { href: 'data:image/png;base64,cached64', type: 'image/png' },
          },
        }),
      )
      runPrePaint(false)
      expect(link.getAttribute('href')).toBe('data:image/png;base64,cached64')
      expect(link.getAttribute('type')).toBe('image/png')

      // 4. Custom favicon overrides logo and BrandMark.
      localStorage.setItem(
        'idekube.paint',
        JSON.stringify({
          light: {},
          dark: {},
          logo: '/v1/branding/images/logo?v=1',
          favicon: '/v1/branding/images/favicon?v=2',
          faviconType: 'image/svg+xml',
        }),
      )
      runPrePaint(false)
      expect(link.getAttribute('href')).toBe('/v1/branding/images/favicon?v=2')
      expect(link.getAttribute('type')).toBe('image/svg+xml')
    } finally {
      link.remove()
    }
  })
})
