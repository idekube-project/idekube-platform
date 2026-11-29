// @vitest-environment jsdom
import { describe, expect, test } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import { createI18n } from 'vue-i18n'
import { TooltipProvider } from '@/components/ui/tooltip'
import en from '@/i18n/en'
import EntriesEditor from './EntriesEditor.vue'

function mountEditor(
  initial: Record<string, number>,
  keyOptions?: { value: string; label: string }[],
) {
  const host = document.createElement('div')
  document.body.appendChild(host)
  const model = ref<Record<string, number>>(initial)
  const i18n = createI18n({ legacy: false, locale: 'en', messages: { en } })
  const app = createApp({
    render: () =>
      h(TooltipProvider, null, {
        default: () =>
          h(EntriesEditor, {
            label: 'Accelerators',
            pairs: true,
            numeric: true,
            keyOptions,
            modelValue: model.value,
            'onUpdate:modelValue': (value: string[] | Record<string, string | number>) => {
              model.value = value as Record<string, number>
            },
          }),
      }),
  })
  app.use(i18n)
  app.mount(host)
  return {
    host,
    model,
    cleanup: () => {
      app.unmount()
      host.remove()
    },
  }
}

describe('EntriesEditor', () => {
  test('renders key picker when keyOptions are provided, preserves unknown keys, and defaults new rows to the first unused key', async () => {
    const options = [
      { value: 'ascend-910b3-1-8', label: 'Ascend 910B3 1/8 (ascend-910b3-1-8)' },
      { value: 'ascend-910b3-1-4', label: 'Ascend 910B3 1/4 (ascend-910b3-1-4)' },
    ]
    const { host, model, cleanup } = mountEditor(
      { 'legacy-gpu': 5, 'ascend-910b3-1-8': 2 },
      options,
    )
    try {
      await nextTick()
      await nextTick()
      const triggers = host.querySelectorAll('[data-slot="select-trigger"]')
      expect(triggers.length).toBe(2)
      expect(triggers[0]!.textContent).toContain('legacy-gpu')
      expect(triggers[1]!.textContent).toContain('Ascend 910B3 1/8')

      // Clicking Add selects the remaining unused option (ascend-910b3-1-4) and hides Add once all options are used.
      const addButton = [...host.querySelectorAll('button')].find((b) =>
        b.textContent?.includes('Add'),
      )
      expect(addButton).toBeDefined()
      addButton!.click()
      await nextTick()
      await nextTick()

      expect(Object.keys(model.value)).toEqual([
        'legacy-gpu',
        'ascend-910b3-1-8',
        'ascend-910b3-1-4',
      ])
      const triggersAfter = host.querySelectorAll('[data-slot="select-trigger"]')
      expect(triggersAfter.length).toBe(3)
      expect(triggersAfter[2]!.textContent).toContain('Ascend 910B3 1/4')
      const addAfter = [...host.querySelectorAll('button')].find((b) =>
        b.textContent?.includes('Add'),
      )
      expect(addAfter).toBeUndefined()
    } finally {
      cleanup()
    }
  })

  test('falls back to plain text key input when keyOptions is omitted', () => {
    const { host, cleanup } = mountEditor({ nvidia: 1 })
    try {
      expect(host.querySelectorAll('[data-slot="select-trigger"]').length).toBe(0)
      expect(host.querySelectorAll('input').length).toBe(2)
    } finally {
      cleanup()
    }
  })
})
