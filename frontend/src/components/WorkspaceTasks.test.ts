// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query'
import { beforeAll, describe, expect, test } from 'vitest'
import { createApp, h } from 'vue'
import { TooltipProvider } from '@/components/ui/tooltip'
import { i18n, loadLocale } from '@/i18n'
import en from '@/i18n/en'
import WorkspaceTasks from './WorkspaceTasks.vue'

describe('WorkspaceTasks', () => {
  beforeAll(async () => {
    await loadLocale('en')
  })

  test('renders task logs inside a CopyBlock with copy control', () => {
    const host = document.createElement('div')
    document.body.appendChild(host)
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false, staleTime: Infinity } },
    })
    queryClient.setQueryData(
      ['sidecar', 'tasks', 'ws-1'],
      [
        { name: 'init', state: 'succeeded', root: false, exit_code: 0, log: 'bootstrap ok\n' },
        { name: 'setup', state: 'pending', root: false, exit_code: 0, log: '' },
      ],
    )

    const app = createApp({
      render: () =>
        h(TooltipProvider, null, {
          default: () => h(WorkspaceTasks, { workspace: 'ws-1' }),
        }),
    })
    app.use(VueQueryPlugin, { queryClient })
    app.use(i18n)
    app.mount(host)

    try {
      expect(host.querySelector('pre')?.textContent).toBe('bootstrap ok\n')
      expect(host.querySelector(`button[aria-label="${en.common.copy}"]`)).not.toBeNull()
      expect(host.textContent).toContain(en.tasks.noOutput)
    } finally {
      app.unmount()
      host.remove()
      queryClient.clear()
    }
  })
})
