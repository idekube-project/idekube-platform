// @vitest-environment jsdom
import { describe, expect, test } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createI18n } from 'vue-i18n'
import en from '@/i18n/en'
import LineChart, { type Line } from './LineChart.vue'

function mountChart(lines: Line[]) {
  const host = document.createElement('div')
  document.body.appendChild(host)
  const i18n = createI18n({ legacy: false, locale: 'en', messages: { en } })
  const app = createApp({
    render: () =>
      h(LineChart, {
        lines,
        label: 'CPU usage',
        format: (v: number) => `${v}%`,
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

describe('LineChart', () => {
  test('renders clean empty-data state when lines have no points', () => {
    const { host, cleanup } = mountChart([{ name: 'CPU', points: [] }])
    try {
      const empty = host.querySelector('[role="status"]')
      expect(empty).not.toBeNull()
      expect(empty!.textContent).toContain(en.common.noData)
      expect(host.querySelector('svg')).toBeNull()
    } finally {
      cleanup()
    }
  })

  test('shows accessible value tooltip on focus and steps across points with ArrowRight/ArrowLeft', async () => {
    const { host, cleanup } = mountChart([
      {
        name: 'CPU',
        points: [
          { at: 1_700_000_000, value: 25 },
          { at: 1_700_003_600, value: 80 },
        ],
      },
    ])
    try {
      const plot = host.querySelector<HTMLElement>('[role="img"]')!
      expect(host.querySelector('[role="tooltip"]')).toBeNull()

      plot.dispatchEvent(new FocusEvent('focus'))
      await nextTick()
      expect(host.querySelector('[role="tooltip"]')?.textContent).toContain('25%')

      plot.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true }))
      await nextTick()
      expect(host.querySelector('[role="tooltip"]')?.textContent).toContain('80%')

      plot.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowLeft', bubbles: true }))
      await nextTick()
      expect(host.querySelector('[role="tooltip"]')?.textContent).toContain('25%')

      plot.dispatchEvent(new FocusEvent('blur'))
      await nextTick()
      expect(host.querySelector('[role="tooltip"]')).toBeNull()
    } finally {
      cleanup()
    }
  })
})
