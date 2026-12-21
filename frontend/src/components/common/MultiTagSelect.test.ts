// @vitest-environment jsdom
import { describe, expect, test, vi } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import { createI18n } from 'vue-i18n'
import en from '@/i18n/en'
import MultiTagSelect from './MultiTagSelect.vue'

describe('MultiTagSelect', () => {
  test('supports ArrowDown/ArrowUp/Enter keyboard navigation and labels clear search accurately', async () => {
    const host = document.createElement('div')
    document.body.appendChild(host)
    const model = ref<string[]>([])
    const i18n = createI18n({ legacy: false, locale: 'en', messages: { en } })
    const app = createApp({
      render: () =>
        h(MultiTagSelect, {
          modelValue: model.value,
          'onUpdate:modelValue': (v: string[]) => (model.value = v),
          label: 'Labels',
          options: [
            { value: 'a', label: 'Alpha' },
            { value: 'b', label: 'Beta' },
            { value: 'c', label: 'Gamma' },
          ],
        }),
    })
    app.use(i18n)
    app.mount(host)

    try {
      const trigger = host.querySelector<HTMLButtonElement>('button[role="combobox"]')!
      trigger.click()
      await vi.waitFor(() =>
        expect(document.body.querySelector('[data-slot="popover-content"]')).not.toBeNull(),
      )

      const input = document.body.querySelector<HTMLInputElement>('input[role="combobox"]')!
      input.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true }))
      await nextTick()
      input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }))
      await nextTick()
      expect(model.value).toEqual(['b'])

      input.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowUp', bubbles: true }))
      await nextTick()
      input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }))
      await nextTick()
      expect(model.value).toEqual(['b', 'a'])

      // Typing a query reveals clear search button with "Clear search" aria-label.
      input.value = 'gam'
      input.dispatchEvent(new Event('input', { bubbles: true }))
      await nextTick()
      const clearSearchBtn = document.body.querySelector<HTMLButtonElement>(
        `button[aria-label="${en.common.clearSearch}"]`,
      )
      expect(clearSearchBtn).not.toBeNull()
      clearSearchBtn!.click()
      await nextTick()
      expect(input.value).toBe('')
    } finally {
      app.unmount()
      host.remove()
    }
  })
})
