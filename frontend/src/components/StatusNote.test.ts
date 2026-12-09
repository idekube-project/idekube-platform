// @vitest-environment jsdom
import { beforeAll, describe, expect, test } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { i18n, loadLocale } from '@/i18n'
import StatusNote from './StatusNote.vue'

function mountNote(resource: {
  phase: string
  status_code?: string
  status_message: string
  stop_reason?: string
}) {
  const host = document.createElement('div')
  document.body.appendChild(host)
  const app = createApp({
    render: () => h(StatusNote, { resource, block: true }),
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

describe('StatusNote', () => {
  beforeAll(async () => {
    await loadLocale('en')
  })

  test('renders localized stop_reason when phase is stopped and hides it when running', async () => {
    const stopped = mountNote({
      phase: 'stopped',
      status_message: '',
      stop_reason: 'credit',
    })
    await nextTick()
    try {
      expect(stopped.host.textContent).toContain('ran out of credit')
    } finally {
      stopped.cleanup()
    }

    const running = mountNote({
      phase: 'running',
      status_message: '',
      stop_reason: 'credit',
    })
    await nextTick()
    try {
      expect(running.host.textContent?.trim()).toBe('')
    } finally {
      running.cleanup()
    }
  })
})
