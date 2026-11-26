// @vitest-environment jsdom
import { expect, test } from 'vitest'
import { faviconTypeOf, foreground, lightened, paint } from './brand'

test('text on the brand’s colour stands out', () => {
  expect(foreground('#26707f')).toBe('#ffffff')
  expect(foreground('#7c3aed')).toBe('#ffffff')
  expect(foreground('#4fb3c4')).toBe('#111315')
  expect(foreground(lightened('#7c3aed'))).toBe('#111315')
  expect(foreground('#ffeb3b')).toBe('#111315')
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

test('SVG favicon advertises image/svg+xml via favicon_type or .svg path and applies to <link rel="icon">', async () => {
  const base = {
    primary: '',
    primary_dark: '',
    logo: '',
    login_background: '',
    background: '',
  }
  const fromMeta = paint({
    ...base,
    favicon: 'https://cdn.example.com/v1/branding/images/favicon?v=abcdef1234567890',
    favicon_type: 'image/svg+xml',
  })
  expect(fromMeta?.favicon).toBe(
    'https://cdn.example.com/v1/branding/images/favicon?v=abcdef1234567890',
  )
  expect(fromMeta?.faviconType).toBe('image/svg+xml')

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
  const { paint: applyPaint } = await import('@/composables/theme')

  applyPaint(fromMeta, false)
  expect(link.getAttribute('href')).toBe(
    'https://cdn.example.com/v1/branding/images/favicon?v=abcdef1234567890',
  )
  expect(link.getAttribute('type')).toBe('image/svg+xml')

  applyPaint(paint({ ...base, favicon: '/v1/branding/images/favicon?v=1' }), false)
  expect(link.hasAttribute('type')).toBe(false)

  applyPaint(undefined, false)
  expect(link.getAttribute('href')).toBe('/favicon.svg')
  expect(link.getAttribute('type')).toBe('image/svg+xml')
  link.remove()
})
