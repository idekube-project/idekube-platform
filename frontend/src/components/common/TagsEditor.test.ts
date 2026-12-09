// @vitest-environment jsdom
import { describe, expect, test } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import { createI18n } from 'vue-i18n'
import en from '@/i18n/en'
import TagsEditor from './TagsEditor.vue'

function mountTags(initial: string[] = []) {
  const host = document.createElement('div')
  document.body.appendChild(host)
  const model = ref<string[]>(initial)
  const i18n = createI18n({ legacy: false, locale: 'en', messages: { en } })
  const app = createApp({
    render: () =>
      h(TagsEditor, {
        label: 'Tags',
        modelValue: model.value,
        'onUpdate:modelValue': (value: string[]) => {
          model.value = value
        },
      }),
  })
  app.use(i18n)
  app.mount(host)
  return {
    host,
    model,
    input: () => host.querySelector<HTMLInputElement>('input')!,
    cleanup: () => {
      app.unmount()
      host.remove()
    },
  }
}

describe('TagsEditor', () => {
  test('ignores Enter while IME composition is active and commits once composition ends', async () => {
    const { model, input, cleanup } = mountTags()
    try {
      const el = input()
      el.value = '人工智能'
      el.dispatchEvent(new Event('input', { bubbles: true }))
      await nextTick()

      const composingEnter = new KeyboardEvent('keydown', {
        key: 'Enter',
        isComposing: true,
        bubbles: true,
        cancelable: true,
      })
      el.dispatchEvent(composingEnter)
      await nextTick()

      expect(composingEnter.defaultPrevented).toBe(false)
      expect(model.value).toEqual([])
      expect(el.value).toBe('人工智能')

      const normalEnter = new KeyboardEvent('keydown', {
        key: 'Enter',
        isComposing: false,
        bubbles: true,
        cancelable: true,
      })
      el.dispatchEvent(normalEnter)
      await nextTick()

      expect(normalEnter.defaultPrevented).toBe(true)
      expect(model.value).toEqual(['人工智能'])
      expect(el.value).toBe('')
    } finally {
      cleanup()
    }
  })

  test('splits pasted ASCII and full-width comma-separated tags cleanly without 32-char total truncation', async () => {
    const { model, input, cleanup } = mountTags(['existing'])
    try {
      const el = input()
      const pasteEvent = new Event('paste', { bubbles: true, cancelable: true }) as ClipboardEvent
      Object.defineProperty(pasteEvent, 'clipboardData', {
        value: {
          getData: () =>
            'alpha-tag-1234567890, beta-tag-1234567890，gamma-tag-1234567890, existing,  delta ',
        },
      })
      el.dispatchEvent(pasteEvent)
      await nextTick()

      expect(pasteEvent.defaultPrevented).toBe(true)
      expect(model.value).toEqual([
        'existing',
        'alpha-tag-1234567890',
        'beta-tag-1234567890',
        'gamma-tag-1234567890',
        'delta',
      ])
      expect(el.value).toBe('')
    } finally {
      cleanup()
    }
  })

  test('commits tag on full-width comma keydown', async () => {
    const { model, input, cleanup } = mountTags()
    try {
      const el = input()
      el.value = '中文标签'
      el.dispatchEvent(new Event('input', { bubbles: true }))
      await nextTick()

      const comma = new KeyboardEvent('keydown', {
        key: '，',
        bubbles: true,
        cancelable: true,
      })
      el.dispatchEvent(comma)
      await nextTick()

      expect(comma.defaultPrevented).toBe(true)
      expect(model.value).toEqual(['中文标签'])
    } finally {
      cleanup()
    }
  })
})
