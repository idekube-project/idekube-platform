// @vitest-environment jsdom
import { describe, expect, test } from 'vitest'
import { createApp, h } from 'vue'
import OptionSelect from './OptionSelect.vue'

function renderTrigger(props: Record<string, unknown>) {
  const host = document.createElement('div')
  document.body.appendChild(host)
  const app = createApp({
    render: () =>
      h(OptionSelect, {
        modelValue: '',
        options: [{ value: '', label: 'Home (~)' }],
        ...props,
      }),
  })
  app.mount(host)
  const trigger = host.querySelector<HTMLButtonElement>('[data-slot="select-trigger"]')
  return {
    trigger,
    cleanup: () => {
      app.unmount()
      host.remove()
    },
  }
}

describe('OptionSelect', () => {
  test('uses w-full by default and forwards fallthrough attributes to the trigger', () => {
    const { trigger, cleanup } = renderTrigger({ 'aria-label': 'Mount point' })
    try {
      expect(trigger).not.toBeNull()
      expect(trigger!.className.split(/\s+/)).toContain('w-full')
      expect(trigger!.getAttribute('aria-label')).toBe('Mount point')
    } finally {
      cleanup()
    }
  })

  test('lets caller width classes override default w-full via tailwind-merge', () => {
    const { trigger, cleanup } = renderTrigger({ class: 'w-36 shrink-0', 'aria-label': 'Mount' })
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
    const { trigger, cleanup } = renderTrigger({ class: 'md:hidden' })
    try {
      expect(trigger).not.toBeNull()
      const classes = trigger!.className.split(/\s+/)
      expect(classes).toContain('w-full')
      expect(classes).toContain('md:hidden')
    } finally {
      cleanup()
    }
  })
})
