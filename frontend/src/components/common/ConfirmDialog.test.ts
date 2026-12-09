// @vitest-environment jsdom
import { afterEach, describe, expect, test, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createI18n } from 'vue-i18n'
import { confirm, resetConfirm } from '@/composables/confirm'
import en from '@/i18n/en'
import ConfirmDialog from './ConfirmDialog.vue'

function mountConfirm() {
  const host = document.createElement('div')
  document.body.appendChild(host)
  const i18n = createI18n({ legacy: false, locale: 'en', messages: { en } })
  const app = createApp({ render: () => h(ConfirmDialog) })
  app.use(i18n)
  app.mount(host)
  return {
    cleanup: () => {
      app.unmount()
      host.remove()
    },
  }
}

afterEach(() => {
  resetConfirm()
})

describe('ConfirmDialog', () => {
  test('defaults to destructive tone and uses default primary variant when tone is default', async () => {
    const { cleanup } = mountConfirm()
    try {
      const p1 = confirm({ title: 'Delete item?', body: 'Permanent.', action: 'Delete' })
      await nextTick()
      await nextTick()
      const btn1 = [...document.body.querySelectorAll<HTMLButtonElement>('button')].find(
        (b) => b.textContent?.trim() === 'Delete',
      )!
      expect(btn1.dataset.variant).toBe('destructive')
      btn1.click()
      expect(await p1).toBe(true)

      const p2 = confirm({
        title: 'Switch mode?',
        body: 'Safe change.',
        action: 'Continue',
        tone: 'default',
      })
      await nextTick()
      await nextTick()
      const btn2 = [...document.body.querySelectorAll<HTMLButtonElement>('button')].find(
        (b) => b.textContent?.trim() === 'Continue',
      )!
      expect(btn2.dataset.variant).toBe('default')
      btn2.click()
      expect(await p2).toBe(true)
    } finally {
      cleanup()
    }
  })

  test('supports async onConfirm with busy loading state and inline error recovery', async () => {
    const { cleanup } = mountConfirm()
    try {
      let rejectRun!: (err: Error) => void
      const onConfirm = vi.fn(
        () =>
          new Promise<void>((_resolve, reject) => {
            rejectRun = reject
          }),
      )
      const promise = confirm({
        title: 'Run task?',
        body: 'Takes a moment.',
        action: 'Run',
        tone: 'default',
        onConfirm,
      })
      await nextTick()
      await nextTick()

      const runBtn = [...document.body.querySelectorAll<HTMLButtonElement>('button')].find(
        (b) => b.textContent?.trim() === 'Run',
      )!
      const cancelBtn = [...document.body.querySelectorAll<HTMLButtonElement>('button')].find(
        (b) => b.textContent?.trim() === en.common.cancel,
      )!

      runBtn.click()
      await nextTick()
      expect(onConfirm).toHaveBeenCalledTimes(1)
      expect(runBtn.getAttribute('aria-busy')).toBe('true')
      expect(cancelBtn.disabled).toBe(true)

      rejectRun(new Error('server error'))
      await nextTick()
      await nextTick()

      const alert = document.body.querySelector('[role="alert"]')
      expect(alert).not.toBeNull()
      expect(cancelBtn.disabled).toBe(false)

      cancelBtn.click()
      expect(await promise).toBe(false)
    } finally {
      cleanup()
    }
  })
})
