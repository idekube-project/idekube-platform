// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, test } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import { TooltipProvider } from '@/components/ui/tooltip'
import { confirmRequest, resetConfirm } from '@/composables/confirm'
import { i18n, loadLocale } from '@/i18n'
import en from '@/i18n/en'
import type { JsonSchema } from '@/lib/schemaForm'
import ObjectList from './ObjectList.vue'

const itemSchema: JsonSchema = {
  type: 'object',
  properties: {
    name: { type: 'string' },
    title: { type: 'string' },
  },
  required: ['name'],
}

function mountObjectList(initial: Record<string, unknown>[], disabled = false) {
  const host = document.createElement('div')
  document.body.appendChild(host)
  const model = ref(initial)
  const app = createApp({
    render: () =>
      h(TooltipProvider, null, {
        default: () =>
          h(ObjectList, {
            modelValue: model.value,
            'onUpdate:modelValue': (next: Record<string, unknown>[]) => (model.value = next),
            schema: itemSchema,
            root: itemSchema,
            text: (key: string) => ({ label: key }),
            label: 'Providers',
            disabled,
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

describe('ObjectList', () => {
  beforeAll(async () => {
    await loadLocale('en')
  })

  afterEach(() => {
    resetConfirm()
  })

  test('renders an empty-state hint when editable list has 0 items', () => {
    const { host, cleanup } = mountObjectList([])
    try {
      expect(host.textContent).toContain(en.form.emptyList)
      expect(host.textContent).toContain(en.form.add)
    } finally {
      cleanup()
    }
  })

  test('requires confirmation before removing an item', async () => {
    const { host, model, cleanup } = mountObjectList([
      { name: 'okta', title: 'Okta SSO' },
      { name: 'github', title: 'GitHub' },
    ])
    try {
      const removeButtons = host.querySelectorAll<HTMLButtonElement>(
        `button[aria-label="${en.form.remove}"]`,
      )
      expect(removeButtons.length).toBe(2)

      // Cancel keeps the item intact.
      removeButtons[0]!.click()
      await nextTick()
      expect(confirmRequest.value?.title).toContain('Okta SSO')
      confirmRequest.value!.resolve(false)
      await Promise.resolve()
      await nextTick()
      expect(model.value).toHaveLength(2)

      // Confirm removes only the targeted item.
      removeButtons[0]!.click()
      await nextTick()
      confirmRequest.value!.resolve(true)
      await Promise.resolve()
      await nextTick()
      expect(model.value).toEqual([{ name: 'github', title: 'GitHub' }])
    } finally {
      cleanup()
    }
  })
})
