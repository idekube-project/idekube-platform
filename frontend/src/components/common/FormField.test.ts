// @vitest-environment jsdom
import { describe, expect, test } from 'vitest'
import { createApp, h, nextTick, ref, type VNode } from 'vue'
import FormField from './FormField.vue'

function mountField(props: Record<string, unknown>, slot: () => VNode) {
  const host = document.createElement('div')
  document.body.appendChild(host)
  const app = createApp({
    render: () => h(FormField, props as never, { default: slot }),
  })
  app.mount(host)
  return {
    host,
    cleanup: () => {
      app.unmount()
      host.remove()
    },
  }
}

describe('FormField', () => {
  test('links sibling <label> to a single input without wrapping it and renders error + required', async () => {
    const error = ref<string | undefined>('Name is required')
    const host = document.createElement('div')
    document.body.appendChild(host)
    const props = {
      label: 'Name',
      hint: 'Enter a name',
      required: true,
      get error() {
        return error.value
      },
    }
    const { host: el, cleanup } = mountField(props, () => h('input', { type: 'text' }))
    host.remove()
    await nextTick()

    try {
      const root = el.querySelector('[data-slot="field"]')!
      expect(root.tagName).toBe('DIV')

      const label = el.querySelector<HTMLLabelElement>('label[data-slot="field-label"]')!
      const input = el.querySelector<HTMLInputElement>('input')!
      expect(label).not.toBeNull()
      expect(label.contains(input)).toBe(false)
      expect(label.htmlFor).toBe(input.id)
      expect(label.textContent).toContain('*')

      const alert = el.querySelector('[role="alert"]')!
      expect(alert.textContent).toBe('Name is required')
      expect(input.getAttribute('aria-invalid')).toBe('true')

      error.value = undefined
      await nextTick()
      expect(el.querySelector('[role="alert"]')).toBeNull()
      expect(input.getAttribute('aria-invalid')).toBeNull()
    } finally {
      cleanup()
    }
  })

  test('does not wrap or bind a <label> to composite multi-button slots', async () => {
    const { host, cleanup } = mountField({ label: 'Provider kind' }, () =>
      h('div', { role: 'group' }, [
        h('button', { type: 'button' }, 'GitHub'),
        h('button', { type: 'button' }, 'GitLab'),
      ]),
    )
    await nextTick()

    try {
      expect(host.querySelector('label')).toBeNull()
      expect(host.querySelector('span[data-slot="field-label"]')?.textContent?.trim()).toBe(
        'Provider kind',
      )
    } finally {
      cleanup()
    }
  })
})
