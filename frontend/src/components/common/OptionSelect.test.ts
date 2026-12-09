// @vitest-environment jsdom
import { describe, expect, test } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createI18n } from 'vue-i18n'
import en from '@/i18n/en'
import OptionSelect from './OptionSelect.vue'

function renderSelect(props: Record<string, unknown>) {
  const host = document.createElement('div')
  document.body.appendChild(host)
  const i18n = createI18n({ legacy: false, locale: 'en', messages: { en } })
  const app = createApp({
    render: () =>
      h(OptionSelect, {
        modelValue: '',
        options: [{ value: '', label: 'Home (~)' }],
        ...props,
      }),
  })
  app.use(i18n)
  app.mount(host)
  const trigger = host.querySelector<HTMLButtonElement>('[data-slot="select-trigger"]')
  return {
    host,
    trigger,
    cleanup: () => {
      app.unmount()
      host.remove()
    },
  }
}

describe('OptionSelect', () => {
  test('uses w-full by default and forwards fallthrough attributes to the trigger', () => {
    const { trigger, cleanup } = renderSelect({ 'aria-label': 'Mount point' })
    try {
      expect(trigger).not.toBeNull()
      expect(trigger!.className.split(/\s+/)).toContain('w-full')
      expect(trigger!.getAttribute('aria-label')).toBe('Mount point')
    } finally {
      cleanup()
    }
  })

  test('lets caller width classes override default w-full via tailwind-merge', () => {
    const { trigger, cleanup } = renderSelect({ class: 'w-36 shrink-0', 'aria-label': 'Mount' })
    try {
      expect(trigger).not.toBeNull()
      const classes = trigger!.className.split(/\s+/)
      expect(classes).toContain('w-36')
      expect(classes).toContain('shrink-0')
      expect(classes).not.toContain('w-full')
      expect(classes).not.toContain('w-fit')
      expect(trigger!.getAttribute('aria-label')).toBe('Mount')
    } finally {
      cleanup()
    }
  })

  test('preserves w-full when caller passes non-width classes', () => {
    const { trigger, cleanup } = renderSelect({ class: 'md:hidden' })
    try {
      expect(trigger).not.toBeNull()
      const classes = trigger!.className.split(/\s+/)
      expect(classes).toContain('w-full')
      expect(classes).toContain('md:hidden')
    } finally {
      cleanup()
    }
  })

  test('renders a localized empty state when options is empty', async () => {
    const { trigger, cleanup } = renderSelect({
      options: [],
      placeholder: 'Choose one',
      'aria-label': 'Empty select',
    })
    try {
      expect(trigger).not.toBeNull()
      trigger!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }))
      await nextTick()
      await nextTick()
      const content = document.body.querySelector('[data-slot="select-content"]')
      expect(content).not.toBeNull()
      expect(content!.textContent).toContain(en.form.noOptionsAvailable)
    } finally {
      cleanup()
    }
  })
})
