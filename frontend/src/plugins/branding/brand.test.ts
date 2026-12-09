// @vitest-environment jsdom
import { afterEach, expect, test, vi } from 'vitest'
import {
  DEFAULT_DARK_FOREGROUND,
  DEFAULT_DARK_PRIMARY,
  DEFAULT_LIGHT_FOREGROUND,
  DEFAULT_LIGHT_PRIMARY,
  brandMarkFaviconUrl,
  clearFaviconCache,
} from '@/lib/favicon'
import {
  MIN_SURFACE_CONTRAST,
  contrastRatio,
  faviconTypeOf,
  foreground,
  isHexColor,
  lightened,
  paint,
  surfaceContrast,
} from './brand'

afterEach(() => {
  clearFaviconCache()
  document.documentElement.className = ''
  document.documentElement.removeAttribute('style')
  localStorage.clear()
  vi.restoreAllMocks()
})

test('text on the brand’s colour stands out', () => {
  expect(foreground('#26707f')).toBe('#ffffff')
  expect(foreground('#7c3aed')).toBe('#ffffff')
  expect(foreground('#4fb3c4')).toBe('#111315')
  expect(foreground(lightened('#7c3aed'))).toBe('#111315')
  expect(foreground('#ffeb3b')).toBe('#111315')
})

test('invalid or partial hex inputs never produce NaN colours', () => {
  for (const bad of ['', '#', '#1', '#123', '#12345', '#1234567', '#gggggg', '26707f']) {
    expect(isHexColor(bad)).toBe(false)
    expect(lightened(bad)).toBe('')
    expect(foreground(bad)).toBe('#ffffff')
    expect(contrastRatio(bad, '#ffffff')).toBe(0)
    expect(surfaceContrast(bad, 'light')).toBe(0)
    expect(surfaceContrast(bad, 'dark')).toBe(0)
  }
  expect(isHexColor('#26707f')).toBe(true)
  expect(isHexColor('#ABCDEF')).toBe(true)

  const painted = paint({
    primary: '#12',
    primary_dark: '#zz',
    logo: '',
    favicon: '',
    login_background: '',
    background: '',
  })
  expect(painted?.light['--primary']).toBeUndefined()
  expect(painted?.dark['--primary']).toBeUndefined()
})

test('surface contrast flags colours that fade into light or dark cards', () => {
  expect(surfaceContrast('#26707f', 'light')).toBeGreaterThanOrEqual(MIN_SURFACE_CONTRAST)
  expect(surfaceContrast('#4fb3c4', 'dark')).toBeGreaterThanOrEqual(MIN_SURFACE_CONTRAST)
  expect(surfaceContrast('#ffeb3b', 'light')).toBeLessThan(MIN_SURFACE_CONTRAST)
  expect(surfaceContrast('#1e3a8a', 'dark')).toBeLessThan(MIN_SURFACE_CONTRAST)
  expect(contrastRatio('#000000', '#ffffff')).toBeCloseTo(21, 1)
})

test('a backdrop is veiled in each theme’s background, and none is set without one', () => {
  const brand = { primary: '', primary_dark: '', logo: '', favicon: '', login_background: '' }
  const painted = paint({ ...brand, background: '/v1/branding/images/background?v=1' })
  for (const theme of [painted?.light, painted?.dark]) {
    expect(theme?.['--app-backdrop']).toContain('var(--background)')
    expect(theme?.['--app-backdrop']).toContain('url("/v1/branding/images/background?v=1")')
  }
  expect(paint({ ...brand, background: '' })?.light['--app-backdrop']).toBeUndefined()
})

test('favicon follows custom favicon, logo fallback, or theme-coloured BrandMark', async () => {
  const base = {
    primary: '',
    primary_dark: '',
    logo: '',
    login_background: '',
    background: '',
  }
  const fromMeta = paint({
    ...base,
    logo: 'https://cdn.example.com/v1/branding/images/logo?v=1111222233334444',
    logo_type: 'image/png',
    favicon: 'https://cdn.example.com/v1/branding/images/favicon?v=abcdef1234567890',
    favicon_type: 'image/svg+xml',
  })
  expect(fromMeta?.favicon).toBe(
    'https://cdn.example.com/v1/branding/images/favicon?v=abcdef1234567890',
  )
  expect(fromMeta?.faviconType).toBe('image/svg+xml')
  expect(fromMeta?.logo).toBe('https://cdn.example.com/v1/branding/images/logo?v=1111222233334444')
  expect(fromMeta?.logoType).toBe('image/png')

  expect(faviconTypeOf({ favicon: 'https://cdn.example.com/icon.svg?v=1' })).toBe('image/svg+xml')
  expect(faviconTypeOf({ favicon: '/v1/branding/images/favicon?v=1' })).toBeUndefined()
  expect(paint({ ...base, favicon: '' })?.faviconType).toBeUndefined()

  if (!window.matchMedia) {
    Object.defineProperty(window, 'matchMedia', {
      writable: true,
      value: () => ({
        matches: false,
        media: '',
        addEventListener: () => {},
        removeEventListener: () => {},
      }),
    })
  }
  const link = document.createElement('link')
  link.rel = 'icon'
  document.head.appendChild(link)

  try {
    const { activeFavicon, paint: applyPaint } = await import('@/composables/theme')

    // 1. Custom SVG favicon overrides logo and BrandMark.
    applyPaint(fromMeta, false)
    expect(link.getAttribute('href')).toBe(
      'https://cdn.example.com/v1/branding/images/favicon?v=abcdef1234567890',
    )
    expect(link.getAttribute('type')).toBe('image/svg+xml')
    expect(activeFavicon.value.source).toBe('custom')

    // 2. Custom raster favicon clears type attribute when MIME is omitted.
    applyPaint(paint({ ...base, favicon: '/v1/branding/images/favicon?v=1' }), false)
    expect(link.hasAttribute('type')).toBe(false)

    // 3. Resetting custom favicon with a custom logo set falls back to following the logo.
    applyPaint(
      paint({
        ...base,
        logo: '/v1/branding/images/logo?v=logo1',
        logo_type: 'image/png',
        favicon: '',
      }),
      false,
    )
    expect(link.getAttribute('href')).toBe('/v1/branding/images/logo?v=logo1')
    expect(link.getAttribute('type')).toBe('image/png')
    expect(activeFavicon.value.source).toBe('logo')

    // 4. With no custom favicon or logo, BrandMark adapts to brand primary/primary_dark colours.
    const coloured = paint({ ...base, primary: '#aa3300', primary_dark: '#ff9966', favicon: '' })
    applyPaint(coloured, false)
    expect(link.getAttribute('href')).toBe(brandMarkFaviconUrl('#aa3300', foreground('#aa3300')))
    expect(link.getAttribute('type')).toBe('image/svg+xml')
    expect(activeFavicon.value.source).toBe('default')

    applyPaint(coloured, true)
    expect(link.getAttribute('href')).toBe(brandMarkFaviconUrl('#ff9966', foreground('#ff9966')))
    expect(link.getAttribute('type')).toBe('image/svg+xml')

    // 5. Turning branding off clears stored paint and renders default light/dark BrandMark.
    applyPaint(undefined, false)
    expect(localStorage.getItem('idekube.paint')).toBeNull()
    expect(link.getAttribute('href')).toBe(
      brandMarkFaviconUrl(DEFAULT_LIGHT_PRIMARY, DEFAULT_LIGHT_FOREGROUND),
    )
    expect(link.getAttribute('type')).toBe('image/svg+xml')

    applyPaint(undefined, true)
    expect(link.getAttribute('href')).toBe(
      brandMarkFaviconUrl(DEFAULT_DARK_PRIMARY, DEFAULT_DARK_FOREGROUND),
    )
    expect(link.getAttribute('type')).toBe('image/svg+xml')

    // 6. SVG logo using currentColor dynamically adapts to light/dark theme and brand primary.
    const svgLogoData =
      'data:image/svg+xml,' +
      encodeURIComponent(
        '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path d="M0 0h24v24H0z" fill="currentColor"/></svg>',
      )
    const svgBrand = paint({
      ...base,
      primary: '#7c3aed',
      primary_dark: '#c4b5fd',
      logo: svgLogoData,
      logo_type: 'image/svg+xml',
      favicon: '',
    })
    applyPaint(svgBrand, false)
    await new Promise((r) => setTimeout(r, 0))
    expect(link.getAttribute('type')).toBe('image/svg+xml')
    expect(decodeURIComponent(link.getAttribute('href') ?? '')).toContain('color="#7c3aed"')

    // Switching to dark re-tints synchronously from cache.
    applyPaint(svgBrand, true)
    expect(decodeURIComponent(link.getAttribute('href') ?? '')).toContain('color="#c4b5fd"')

    // Resetting back to custom favicon cancels/overrides the logo.
    applyPaint(fromMeta, true)
    expect(link.getAttribute('href')).toBe(fromMeta?.favicon)
  } finally {
    link.remove()
  }
})
