// @vitest-environment jsdom
import { beforeAll, describe, expect, test } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import type { Schemas } from '@/api/client'
import { TooltipProvider } from '@/components/ui/tooltip'
import { i18n, loadLocale } from '@/i18n'
import networkEn from './messages/en'
import RuleList from './RuleList.vue'

type Rule = Schemas['Rule']

const sampleRule: Rule = {
  direction: 'egress',
  action: 'deny',
  protocol: 'tcp',
  ports: '8000-8100',
  peer: '10.0.0.0/8',
  note: 'private',
}

function mountRuleList(initial: Rule[]) {
  const host = document.createElement('div')
  document.body.appendChild(host)
  const saved = ref<Rule[]>(initial)
  const dirtyEvents: boolean[] = []
  const savedEvents: Rule[][] = []

  const app = createApp({
    render: () =>
      h(TooltipProvider, null, {
        default: () =>
          h(RuleList, {
            saved: saved.value,
            saving: false,
            onDirty: (v: boolean) => dirtyEvents.push(v),
            onSave: (rules: Rule[]) => savedEvents.push(rules),
          }),
      }),
  })
  app.use(i18n)
  app.mount(host)

  return {
    host,
    saved,
    dirtyEvents,
    savedEvents,
    cleanup: () => {
      app.unmount()
      host.remove()
      document.body.innerHTML = ''
    },
  }
}

describe('RuleList', () => {
  beforeAll(async () => {
    await loadLocale('en')
  })

  test('preserves dirty draft edits across background saved-prop refetches', async () => {
    const { host, saved, dirtyEvents, cleanup } = mountRuleList([sampleRule])
    try {
      expect(dirtyEvents[dirtyEvents.length - 1]).toBe(false)

      // Delete the existing rule locally to make the draft dirty.
      const deleteBtn = host.querySelector<HTMLButtonElement>('button[aria-label="Delete"]')!
      deleteBtn.click()
      await nextTick()
      expect(dirtyEvents[dirtyEvents.length - 1]).toBe(true)
      expect(host.textContent).toContain(networkEn.none)

      // Simulate a background refetch returning a fresh array copy of the old saved rules.
      saved.value = [{ ...sampleRule }]
      await nextTick()

      // Local dirty state must stay preserved.
      expect(host.textContent).toContain(networkEn.none)
      expect(dirtyEvents[dirtyEvents.length - 1]).toBe(true)
    } finally {
      cleanup()
    }
  })

  test('validates CIDR host bits and port ranges in the rule dialog', async () => {
    const { host, cleanup } = mountRuleList([])
    try {
      const addBtn = [...host.querySelectorAll<HTMLButtonElement>('button')].find((b) =>
        b.textContent?.includes(networkEn.add),
      )!
      addBtn.click()
      await nextTick()

      const dialog = document.body.querySelector<HTMLElement>('[role="dialog"]')!
      expect(dialog).not.toBeNull()

      const peerInput = dialog.querySelector<HTMLInputElement>('input[placeholder="10.0.0.0/8"]')!
      const portsInput = dialog.querySelector<HTMLInputElement>('input[placeholder="8000-8100"]')!
      expect(portsInput.placeholder).toBe('8000-8100')

      // Non-canonical CIDR with host bits set should show host-bits error.
      peerInput.value = '10.0.0.1/8'
      peerInput.dispatchEvent(new Event('input'))
      peerInput.dispatchEvent(new Event('blur'))
      await nextTick()
      expect(dialog.textContent).toContain(networkEn.peerHostBits)

      // Valid IPv6 CIDR clears error.
      peerInput.value = 'fd00::/8'
      peerInput.dispatchEvent(new Event('input'))
      await nextTick()
      expect(dialog.textContent).not.toContain(networkEn.peerHostBits)
      expect(dialog.textContent).not.toContain(networkEn.peerInvalid)

      // Comma-separated port list is rejected with a clear message.
      portsInput.value = '22, 8000-8100'
      portsInput.dispatchEvent(new Event('input'))
      portsInput.dispatchEvent(new Event('blur'))
      await nextTick()
      expect(dialog.textContent).toContain(networkEn.portsInvalid)

      // Valid port range clears error.
      portsInput.value = '8000-8100'
      portsInput.dispatchEvent(new Event('input'))
      await nextTick()
      expect(dialog.textContent).not.toContain(networkEn.portsInvalid)
    } finally {
      cleanup()
    }
  })
})
