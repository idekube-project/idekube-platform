// @vitest-environment jsdom
import { describe, expect, test } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import { createI18n } from 'vue-i18n'
import en from '@/i18n/en'
import FormDialog from './FormDialog.vue'

function mountDialog(options: { loading?: boolean; dirty?: boolean; error?: string } = {}) {
  const host = document.createElement('div')
  document.body.appendChild(host)
  const open = ref(true)
  const loading = ref(options.loading ?? false)
  const dirty = ref(options.dirty ?? false)
  const error = ref(options.error)
  const i18n = createI18n({ legacy: false, locale: 'en', messages: { en } })
  const app = createApp({
    render: () =>
      h(
        FormDialog,
        {
          open: open.value,
          'onUpdate:open': (v: boolean) => (open.value = v),
          title: 'Edit item',
          action: 'Save',
          loading: loading.value,
          dirty: dirty.value,
          error: error.value,
        },
        { default: () => h('input', { type: 'text' }) },
      ),
  })
  app.use(i18n)
  app.mount(host)
  return {
    open,
    loading,
    dirty,
    error,
    cleanup: () => {
      app.unmount()
      host.remove()
    },
  }
}

describe('FormDialog', () => {
  test('renders inline error alert and disables Cancel while loading', async () => {
    const { loading, cleanup } = mountDialog({ loading: true, error: 'Name already taken' })
    try {
      await nextTick()
      await nextTick()
      const alert = document.body.querySelector('[role="alert"]')
      expect(alert).not.toBeNull()
      expect(alert!.textContent).toContain('Name already taken')

      const cancelBtn = [...document.body.querySelectorAll<HTMLButtonElement>('button')].find(
        (b) => b.textContent?.trim() === en.common.cancel,
      )!
      expect(cancelBtn.disabled).toBe(true)

      loading.value = false
      await nextTick()
      expect(cancelBtn.disabled).toBe(false)
    } finally {
      cleanup()
    }
  })

  test('blocks Escape dismissal while dirty or loading and allows it once clean', async () => {
    const { open, dirty, loading, cleanup } = mountDialog({ dirty: true })
    try {
      await nextTick()
      await nextTick()
      const content = document.body.querySelector<HTMLElement>('[data-slot="dialog-content"]')!
      content.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }),
      )
      await nextTick()
      expect(open.value).toBe(true)

      dirty.value = false
      loading.value = true
      await nextTick()
      content.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }),
      )
      await nextTick()
      expect(open.value).toBe(true)

      loading.value = false
      await nextTick()
      content.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }),
      )
      await nextTick()
      expect(open.value).toBe(false)
    } finally {
      cleanup()
    }
  })
})
