// @vitest-environment jsdom
import { beforeAll, describe, expect, test } from 'vitest'
import { createApp, h, nextTick, ref, type VNode } from 'vue'
import { createI18n } from 'vue-i18n'
import CodeEditor from '@/components/code/CodeEditor.vue'
import en from '@/i18n/en'
import YamlEditor from './YamlEditor.vue'

beforeAll(() => {
  // jsdom omits layout geometry APIs that CodeMirror invokes in rAF measurements.
  if (!Range.prototype.getClientRects) {
    Range.prototype.getClientRects = () => ({ length: 0, item: () => null }) as never
  }
  if (!Range.prototype.getBoundingClientRect) {
    Range.prototype.getBoundingClientRect = () => new DOMRect(0, 0, 0, 0)
  }
})

function mountEditor(render: () => VNode) {
  const host = document.createElement('div')
  document.body.appendChild(host)
  const i18n = createI18n({ legacy: false, locale: 'en', messages: { en } })
  const app = createApp({ render })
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

describe('YamlEditor & CodeEditor', () => {
  test('CodeEditor updates readonly state reactively via Compartment', async () => {
    const text = ref('hello: world')
    const readonly = ref(true)
    const { host, cleanup } = mountEditor(() =>
      h(CodeEditor, {
        label: 'Config',
        modelValue: text.value,
        'onUpdate:modelValue': (v: string) => (text.value = v),
        readonly: readonly.value,
      }),
    )

    try {
      await nextTick()
      const content = host.querySelector<HTMLElement>('.cm-content')!
      expect(content.getAttribute('contenteditable')).toBe('false')

      readonly.value = false
      await nextTick()
      expect(content.getAttribute('contenteditable')).toBe('true')

      readonly.value = true
      await nextTick()
      expect(content.getAttribute('contenteditable')).toBe('false')
    } finally {
      cleanup()
    }
  })

  test('YamlEditor renders visible inline role=alert error text on invalid YAML', async () => {
    const model = ref<unknown>({ key: 'value' })
    const { host, cleanup } = mountEditor(() =>
      h(YamlEditor, {
        label: 'YAML',
        modelValue: model.value,
        'onUpdate:modelValue': (v: unknown) => (model.value = v),
      }),
    )

    try {
      await nextTick()
      expect(host.querySelector('[role="alert"]')).toBeNull()

      const content = host.querySelector<HTMLElement>('.cm-content')!
      // Inject invalid YAML through CodeMirror's DOM contenteditable mutation.
      content.textContent = 'foo: [unclosed'
      content.dispatchEvent(new Event('input', { bubbles: true }))
      await new Promise((r) => setTimeout(r, 30))
      await nextTick()

      const alert = host.querySelector('[role="alert"]')
      expect(alert).not.toBeNull()
      expect(alert!.textContent).toContain(en.form.invalidYaml)
    } finally {
      cleanup()
    }
  })
})
