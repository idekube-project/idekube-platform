// @vitest-environment jsdom
import { beforeAll, describe, expect, test } from 'vitest'
import { createApp, h, nextTick, reactive } from 'vue'
import { i18n, loadLocale } from '@/i18n'
import { mbToGb } from '@/lib/format'
import ResourceFields, { type ResourceValues } from './ResourceFields.vue'

function mountFields(props: {
  modelValue: ResourceValues
  keys: ('cpu_m' | 'memory_mb' | 'storage_mb')[]
  min?: ResourceValues
  max?: ResourceValues
}) {
  const host = document.createElement('div')
  document.body.appendChild(host)
  const app = createApp({
    render: () =>
      h(ResourceFields, {
        ...props,
        'onUpdate:modelValue': (next: ResourceValues) => Object.assign(props.modelValue, next),
      }),
  })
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

describe('ResourceFields', () => {
  beforeAll(async () => {
    await loadLocale('en')
  })

  test('clamps HTML5 max >= min and never renders negative available hints', async () => {
    const model = reactive<ResourceValues>({ cpu_m: 100, storage_mb: 128 })
    const { host, cleanup } = mountFields({
      modelValue: model,
      keys: ['cpu_m', 'storage_mb'],
      min: { cpu_m: 100, storage_mb: 128 },
      max: { cpu_m: -2000, storage_mb: 0 },
    })
    await nextTick()

    try {
      const inputs = host.querySelectorAll<HTMLInputElement>('input[type="number"]')
      expect(inputs.length).toBe(2)
      expect(Number(inputs[0]!.min)).toBe(0.1)
      expect(Number(inputs[0]!.max)).toBeGreaterThanOrEqual(Number(inputs[0]!.min))
      expect(Number(inputs[1]!.min)).toBe(mbToGb(128))
      expect(Number(inputs[1]!.max)).toBeGreaterThanOrEqual(Number(inputs[1]!.min))

      const hints = [...host.querySelectorAll('[data-slot="field-description"]')].map(
        (el) => el.textContent,
      )
      expect(hints[0]).toContain('0')
      expect(hints[0]).not.toContain('-2')
      expect(hints[1]).toContain('0')
    } finally {
      cleanup()
    }
  })
})
