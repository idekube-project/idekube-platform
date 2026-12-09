// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query'
import { beforeAll, describe, expect, test } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import type { Schemas } from '@/api/client'
import { TooltipProvider } from '@/components/ui/tooltip'
import { i18n, loadLocale } from '@/i18n'
import AcceleratorsEditor from './AcceleratorsEditor.vue'

const usageWith = (gpuQuota: number, gpuUsed = 0): Schemas['Usage'] => ({
  quota: {
    workspaces: 5,
    cpu_m: 8000,
    memory_mb: 16384,
    storage_mb: 51200,
    gpu: gpuQuota,
    bandwidth_mbps: 0,
    archive_mb: 0,
    accelerators: {},
  },
  used: {
    workspaces: 1,
    cpu_m: 1000,
    memory_mb: 1024,
    storage_mb: 1024,
    gpu: gpuUsed,
    bandwidth_mbps: 0,
    archive_mb: 0,
    accelerators: {},
  },
})

function mountEditor(props: {
  initial?: Schemas['AcceleratorRequest'][]
  tiers: string[]
  usage: Schemas['Usage']
  held?: {
    cpu_m: number
    memory_mb: number
    gpu: number
    accelerator: string
    devices?: Schemas['AcceleratorRequest'][]
  }
  running: boolean
}) {
  const rows = ref<Schemas['AcceleratorRequest'][]>(props.initial ?? [])
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const host = document.createElement('div')
  document.body.appendChild(host)
  const app = createApp({
    render: () =>
      h(TooltipProvider, null, {
        default: () =>
          h(AcceleratorsEditor, {
            modelValue: rows.value,
            'onUpdate:modelValue': (next: Schemas['AcceleratorRequest'][]) => (rows.value = next),
            tiers: props.tiers,
            usage: props.usage,
            held: props.held,
            running: props.running,
          }),
      }),
  })
  app.use(i18n)
  app.use(VueQueryPlugin, { queryClient })
  app.mount(host)
  return {
    host,
    cleanup: () => {
      app.unmount()
      host.remove()
    },
  }
}

describe('AcceleratorsEditor', () => {
  beforeAll(async () => {
    await loadLocale('en')
  })

  test('prevents adding GPUs when running GPU quota is 0', async () => {
    const { host, cleanup } = mountEditor({
      tiers: ['nvidia'],
      usage: usageWith(0, 0),
      running: true,
    })
    await nextTick()

    try {
      expect(host.querySelector('button')).toBeNull()
      expect(host.textContent).toContain('No accelerator quota')
    } finally {
      cleanup()
    }
  })

  test('does not clamp max to 1 when existing row exceeds 0 available quota, and allows non-growing held edits', async () => {
    const over = mountEditor({
      initial: [{ class: 'nvidia', count: 1 }],
      tiers: ['nvidia'],
      usage: usageWith(0, 0),
      running: true,
    })
    await nextTick()
    try {
      const input = over.host.querySelector<HTMLInputElement>('input[type="number"]')!
      expect(input.max).toBe('0')
      expect(over.host.querySelector('[role="alert"]')).not.toBeNull()
    } finally {
      over.cleanup()
    }

    // Over-quota team editing a running workspace that already holds 1 GPU keeps max >= 1.
    const heldEdit = mountEditor({
      initial: [{ class: 'nvidia', count: 1 }],
      tiers: ['nvidia'],
      usage: usageWith(1, 2),
      held: {
        cpu_m: 1000,
        memory_mb: 1024,
        gpu: 1,
        accelerator: 'nvidia',
        devices: [{ class: 'nvidia', count: 1 }],
      },
      running: true,
    })
    await nextTick()
    try {
      const input = heldEdit.host.querySelector<HTMLInputElement>('input[type="number"]')!
      expect(input.max).toBe('1')
      expect(heldEdit.host.querySelector('[role="alert"]')).toBeNull()
    } finally {
      heldEdit.cleanup()
    }
  })
})
