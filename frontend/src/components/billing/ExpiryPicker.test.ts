// @vitest-environment jsdom
import { beforeAll, describe, expect, test } from 'vitest'
import { createApp, defineComponent, h, nextTick, ref, type VNode } from 'vue'
import { i18n, loadLocale } from '@/i18n'
import ExpiryPicker from './ExpiryPicker.vue'
import type { ExpiryValue } from './text'

function mountPicker(initial: ExpiryValue, props: Record<string, unknown> = {}) {
  const host = document.createElement('div')
  document.body.appendChild(host)
  const model = ref<ExpiryValue>(initial)
  const wrapper = defineComponent({
    setup() {
      return () =>
        h(ExpiryPicker, {
          modelValue: model.value,
          'onUpdate:modelValue': (next: ExpiryValue) => {
            model.value = next
          },
          ...props,
        })
    },
  })
  const app = createApp(wrapper)
  app.use(i18n)
  const vm = app.mount(host)
  function selectMode(next: string) {
    const children = vm.$.subTree.component?.subTree.children
    if (!Array.isArray(children)) throw new Error('expected array children in ExpiryPicker')
    const optionSelect = children[0] as VNode
    optionSelect.component!.emit('update:modelValue', next)
  }
  return {
    host,
    model,
    selectMode,
    cleanup: () => {
      app.unmount()
      host.remove()
    },
  }
}

describe('ExpiryPicker', () => {
  beforeAll(() => loadLocale('en'))

  test('stays in custom_duration mode when switching from preset and while editing or clearing', async () => {
    const { host, model, selectMode, cleanup } = mountPicker({})
    try {
      // Switch mode via OptionSelect update event to custom_duration (defaults to 7d, which is also a preset).
      selectMode('custom_duration')
      await nextTick()
      await nextTick()

      // Must keep the custom number input visible instead of snapping back to preset '7d'.
      const numInput = host.querySelector<HTMLInputElement>('input[type="number"]')
      expect(numInput).not.toBeNull()
      expect(model.value).toEqual({ expires_in: '7d' })

      // Clearing the input mid-edit emits {} without closing custom_duration mode.
      numInput!.value = ''
      numInput!.dispatchEvent(new Event('input'))
      await nextTick()
      await nextTick()
      expect(host.querySelector<HTMLInputElement>('input[type="number"]')).not.toBeNull()
      expect(model.value).toEqual({})

      // Typing a custom value updates the emitted duration cleanly.
      numInput!.value = '45'
      numInput!.dispatchEvent(new Event('input'))
      await nextTick()
      await nextTick()
      expect(model.value).toEqual({ expires_in: '45d' })

      // External parent reset (new empty object) returns picker to permanent and hides custom input.
      model.value = {}
      await nextTick()
      await nextTick()
      expect(host.querySelector<HTMLInputElement>('input[type="number"]')).toBeNull()
    } finally {
      cleanup()
    }
  })

  test('stays in custom_date mode when clearing datetime input mid-edit', async () => {
    const { host, model, selectMode, cleanup } = mountPicker({}, { required: true })
    try {
      await nextTick()
      expect(model.value).toEqual({ expires_in: '7d' })

      selectMode('custom_date')
      await nextTick()
      await nextTick()

      const dtInput = host.querySelector<HTMLInputElement>('input[type="datetime-local"]')
      expect(dtInput).not.toBeNull()
      expect(model.value.expires_at).toBeTruthy()

      // Clearing the datetime input mid-edit must not snap mode back to '7d'.
      dtInput!.value = ''
      dtInput!.dispatchEvent(new Event('input'))
      await nextTick()
      await nextTick()
      expect(host.querySelector<HTMLInputElement>('input[type="datetime-local"]')).not.toBeNull()
      expect(model.value).toEqual({})
    } finally {
      cleanup()
    }
  })
})
