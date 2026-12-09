// @vitest-environment jsdom
import { describe, expect, test } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import { createI18n } from 'vue-i18n'
import { TooltipProvider } from '@/components/ui/tooltip'
import en from '@/i18n/en'
import EntriesEditor from './EntriesEditor.vue'

function mountEditor(
  initial: string[] | Record<string, string | number>,
  options: {
    pairs?: boolean
    numeric?: boolean
    keyOptions?: { value: string; label: string }[]
  } = { pairs: true, numeric: true },
) {
  const host = document.createElement('div')
  document.body.appendChild(host)
  const model = ref<string[] | Record<string, string | number>>(initial)
  const i18n = createI18n({ legacy: false, locale: 'en', messages: { en } })
  const app = createApp({
    render: () =>
      h(TooltipProvider, null, {
        default: () =>
          h(EntriesEditor, {
            label: 'Entries',
            pairs: options.pairs,
            numeric: options.numeric,
            keyOptions: options.keyOptions,
            modelValue: model.value,
            'onUpdate:modelValue': (value: string[] | Record<string, string | number>) => {
              model.value = value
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

function setInput(input: HTMLInputElement, value: string) {
  input.value = value
  input.dispatchEvent(new Event('input', { bubbles: true }))
}

describe('EntriesEditor', () => {
  test('renders key picker when keyOptions are provided, preserves unknown keys, and defaults new rows without coercing null to 0', async () => {
    const options = [
      { value: 'ascend-910b3-1-8', label: 'Ascend 910B3 1/8 (ascend-910b3-1-8)' },
      { value: 'ascend-910b3-1-4', label: 'Ascend 910B3 1/4 (ascend-910b3-1-4)' },
    ]
    const { host, model, cleanup } = mountEditor(
      { 'legacy-gpu': 5, 'ascend-910b3-1-8': 2 },
      { pairs: true, numeric: true, keyOptions: options },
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

      // Empty numeric value stays out of model until a number is entered.
      expect(model.value).toEqual({ 'legacy-gpu': 5, 'ascend-910b3-1-8': 2 })
      const triggersAfter = host.querySelectorAll('[data-slot="select-trigger"]')
      expect(triggersAfter.length).toBe(3)
      expect(triggersAfter[2]!.textContent).toContain('Ascend 910B3 1/4')
      const addAfter = [...host.querySelectorAll('button')].find((b) =>
        b.textContent?.includes('Add'),
      )
      expect(addAfter).toBeUndefined()

      // Entering a number (including 0) emits the new key into model.
      const numericInputs = host.querySelectorAll<HTMLInputElement>('input[type="number"]')
      expect(numericInputs.length).toBe(3)
      setInput(numericInputs[2]!, '3')
      await nextTick()
      expect(model.value).toEqual({
        'legacy-gpu': 5,
        'ascend-910b3-1-8': 2,
        'ascend-910b3-1-4': 3,
      })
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

  test('flags duplicate keys visibly and preserves the first entry instead of silently overwriting', async () => {
    const { host, model, cleanup } = mountEditor(
      { alpha: 'first' },
      { pairs: true, numeric: false },
    )
    try {
      const addButton = [...host.querySelectorAll('button')].find((b) =>
        b.textContent?.includes('Add'),
      )!
      addButton.click()
      await nextTick()

      const keyInputs = host.querySelectorAll<HTMLInputElement>('input[data-entry-key]')
      const allInputs = host.querySelectorAll<HTMLInputElement>('input')
      setInput(keyInputs[1]!, 'alpha')
      setInput(allInputs[3]!, 'second')
      await nextTick()

      expect(model.value).toEqual({ alpha: 'first' })
      expect(keyInputs[0]!.getAttribute('aria-invalid')).toBe('true')
      expect(keyInputs[1]!.getAttribute('aria-invalid')).toBe('true')
      expect(keyInputs[1]!.validity.customError).toBe(true)
      const alerts = host.querySelectorAll('[role="alert"]')
      expect(alerts.length).toBe(2)
      expect(alerts[0]!.textContent).toContain(en.form.duplicateKey)

      setInput(keyInputs[1]!, 'beta')
      await nextTick()
      expect(model.value).toEqual({ alpha: 'first', beta: 'second' })
      expect(host.querySelectorAll('[role="alert"]').length).toBe(0)
      expect(keyInputs[1]!.validity.customError).toBe(false)
    } finally {
      cleanup()
    }
  })

  test('allows typing spaces cleanly and trims on blur', async () => {
    const { host, model, cleanup } = mountEditor([], { pairs: false })
    try {
      const addButton = [...host.querySelectorAll('button')].find((b) =>
        b.textContent?.includes('Add'),
      )!
      addButton.click()
      await nextTick()

      const input = host.querySelector<HTMLInputElement>('input')!
      setInput(input, '  hello ')
      await nextTick()
      expect(input.value).toBe('  hello ')
      expect(model.value).toEqual(['hello'])

      setInput(input, '  hello world  ')
      await nextTick()
      expect(input.value).toBe('  hello world  ')
      expect(model.value).toEqual(['hello world'])

      input.dispatchEvent(new FocusEvent('blur', { bubbles: true }))
      await nextTick()
      expect(input.value).toBe('hello world')
      expect(model.value).toEqual(['hello world'])
    } finally {
      cleanup()
    }
  })

  test('does not coerce empty numeric null to 0 when typing a key, but preserves explicit 0', async () => {
    const { host, model, cleanup } = mountEditor({}, { pairs: true, numeric: true })
    try {
      const addButton = [...host.querySelectorAll('button')].find((b) =>
        b.textContent?.includes('Add'),
      )!
      addButton.click()
      await nextTick()

      const keyInput = host.querySelector<HTMLInputElement>('input[data-entry-key]')!
      const valInput = host.querySelector<HTMLInputElement>('input[type="number"]')!
      setInput(keyInput, 'gpu')
      await nextTick()
      expect(model.value).toEqual({})

      setInput(valInput, '0')
      await nextTick()
      expect(model.value).toEqual({ gpu: 0 })
    } finally {
      cleanup()
    }
  })
})
