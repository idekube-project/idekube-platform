// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, test, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { TooltipProvider } from '@/components/ui/tooltip'
import { toast } from '@/composables/toast'
import { i18n, loadLocale } from '@/i18n'
import en from '@/i18n/en'
import * as clipboard from '@/lib/clipboard'
import CopyBlock from './CopyBlock.vue'

function mountCopyBlock(props: Record<string, unknown>) {
  const host = document.createElement('div')
  document.body.appendChild(host)
  const app = createApp({
    render: () => h(TooltipProvider, null, { default: () => h(CopyBlock, props as never) }),
  })
  app.use(i18n)
  app.mount(host)
  return {
    host,
    cleanup: () => {
      app.unmount()
      host.remove()
    },
  }
}

describe('CopyBlock', () => {
  beforeAll(async () => {
    await loadLocale('en')
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  test('shows copied feedback only when copyText succeeds and toasts on failure', async () => {
    const copySpy = vi.spyOn(clipboard, 'copyText').mockResolvedValueOnce(false)
    const toastError = vi.spyOn(toast, 'error').mockImplementation(() => '')
    const { host, cleanup } = mountCopyBlock({ text: 'my-secret', inline: true, secret: true })

    try {
      expect(host.querySelector('code')?.textContent).toBe('••••••••••••')
      const copyBtn = host.querySelector<HTMLButtonElement>(
        `button[aria-label="${en.common.copy}"]`,
      )!
      copyBtn.click()
      await Promise.resolve()
      await nextTick()

      expect(copySpy).toHaveBeenCalledWith('my-secret', expect.any(HTMLElement))
      expect(toastError).toHaveBeenCalledWith(en.common.copyFailed)
      expect(copyBtn.getAttribute('aria-label')).toBe(en.common.copy)
      expect(host.querySelector('[aria-live="polite"]')?.textContent).toBe(en.common.copyFailed)

      copySpy.mockResolvedValueOnce(true)
      copyBtn.click()
      await Promise.resolve()
      await nextTick()

      expect(copyBtn.getAttribute('aria-label')).toBe(en.common.copied)
      expect(host.querySelector('[aria-live="polite"]')?.textContent).toBe(en.common.copied)

      const showBtn = host.querySelector<HTMLButtonElement>(
        `button[aria-label="${en.common.show}"]`,
      )!
      showBtn.click()
      await nextTick()
      expect(host.querySelector('code')?.textContent).toBe('my-secret')
    } finally {
      cleanup()
    }
  })
})
