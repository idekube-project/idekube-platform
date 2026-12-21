// @vitest-environment jsdom
import { expect, test, vi } from 'vitest'

test('the console can mount when an embedded page cannot access browser storage', async () => {
  const storage = vi.spyOn(window, 'localStorage', 'get').mockImplementation(() => {
    throw new DOMException('Storage blocked', 'SecurityError')
  })
  try {
    const { locale, LOCALES } = await import('./index')
    expect(Object.keys(LOCALES)).toContain(locale.value)
  } finally {
    storage.mockRestore()
  }
})
