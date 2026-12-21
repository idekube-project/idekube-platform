// @vitest-environment jsdom
import { describe, expect, test, vi } from 'vitest'
import { createApp, h, nextTick, ref, type VNode } from 'vue'
import { createI18n } from 'vue-i18n'
import en from '@/i18n/en'
import SearchSelect, { type SearchSelectOption } from './SearchSelect.vue'
import TeamPicker, { type TeamPickerItem } from './TeamPicker.vue'

function mountWithI18n(render: () => VNode) {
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

function mountSearchSelect(props: {
  options: SearchSelectOption[]
  loading?: boolean
  error?: unknown
  modelValue?: string
  ariaLabel?: string
}) {
  const model = ref(props.modelValue ?? '')
  const onRetry = vi.fn()
  const mounted = mountWithI18n(() =>
    h(SearchSelect, {
      modelValue: model.value,
      'onUpdate:modelValue': (v: string) => (model.value = v),
      options: props.options,
      loading: props.loading,
      error: props.error,
      ariaLabel: props.ariaLabel ?? 'Pick item',
      onRetry,
    }),
  )
  return {
    ...mounted,
    model,
    onRetry,
    trigger: () => mounted.host.querySelector<HTMLButtonElement>('button[role="combobox"]')!,
  }
}

describe('SearchSelect', () => {
  test('exposes combobox ARIA attributes and skips disabled options on keyboard navigation', async () => {
    const { trigger, model, cleanup } = mountSearchSelect({
      options: [
        { value: 'a', label: 'Alpha' },
        { value: 'b', label: 'Beta (disabled)', disabled: true },
        { value: 'c', label: 'Gamma' },
      ],
    })
    try {
      const btn = trigger()
      expect(btn.getAttribute('role')).toBe('combobox')
      expect(btn.getAttribute('aria-haspopup')).toBe('listbox')
      expect(btn.getAttribute('aria-expanded')).toBe('false')
      const listId = btn.getAttribute('aria-controls')
      expect(listId).toBeTruthy()

      btn.click()
      await vi.waitFor(() =>
        expect(document.body.querySelector('[data-slot="popover-content"]')).not.toBeNull(),
      )

      expect(btn.getAttribute('aria-expanded')).toBe('true')
      const listbox = document.body.querySelector<HTMLElement>(`[id="${listId}"]`)!
      expect(listbox.getAttribute('role')).toBe('listbox')

      const searchInput = document.body.querySelector<HTMLInputElement>('input[type="search"]')!
      expect(searchInput.getAttribute('role')).toBe('combobox')
      expect(searchInput.getAttribute('aria-controls')).toBe(listId)
      expect(searchInput.getAttribute('aria-activedescendant')).toBe(`${listId}-opt-0`)

      // ArrowDown skips disabled index 1 and lands on index 2 (Gamma).
      searchInput.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true }))
      await nextTick()
      expect(searchInput.getAttribute('aria-activedescendant')).toBe(`${listId}-opt-2`)

      // ArrowUp skips disabled index 1 and returns to index 0 (Alpha).
      searchInput.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowUp', bubbles: true }))
      await nextTick()
      expect(searchInput.getAttribute('aria-activedescendant')).toBe(`${listId}-opt-0`)

      // ArrowDown -> Gamma, Enter selects Gamma.
      searchInput.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true }))
      await nextTick()
      searchInput.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }))
      await nextTick()
      expect(model.value).toBe('c')
    } finally {
      cleanup()
    }
  })

  test('renders loading indicator with 0 items and error + Retry state instead of Nothing matches', async () => {
    const loadingMount = mountSearchSelect({ options: [], loading: true })
    try {
      loadingMount.trigger().click()
      await vi.waitFor(() =>
        expect(document.body.querySelector('[data-slot="popover-content"]')).not.toBeNull(),
      )
      expect(document.body.textContent).toContain(en.common.loading)
    } finally {
      loadingMount.cleanup()
    }

    const errorMount = mountSearchSelect({ options: [], error: new Error('boom') })
    try {
      errorMount.trigger().click()
      await vi.waitFor(() =>
        expect(document.body.querySelector('[data-slot="popover-content"]')).not.toBeNull(),
      )
      const alert = document.body.querySelector('[role="alert"]')
      expect(alert).not.toBeNull()
      expect(alert!.textContent).toContain(en.table.loadFailed)
      expect(document.body.textContent).not.toContain(en.table.noMatches)

      const retryBtn = [...alert!.querySelectorAll('button')].find((b) =>
        b.textContent?.includes(en.common.retry),
      )!
      retryBtn.click()
      expect(errorMount.onRetry).toHaveBeenCalledTimes(1)
    } finally {
      errorMount.cleanup()
    }
  })

  test('distinguishes empty options (No items available) from non-matching search (Nothing matches)', async () => {
    const emptyMount = mountSearchSelect({ options: [] })
    try {
      emptyMount.trigger().click()
      await vi.waitFor(() =>
        expect(document.body.querySelector('[data-slot="popover-content"]')).not.toBeNull(),
      )
      expect(document.body.textContent).toContain(en.common.noItems)

      const searchInput = document.body.querySelector<HTMLInputElement>('input[type="search"]')!
      searchInput.value = 'zzz'
      searchInput.dispatchEvent(new Event('input', { bubbles: true }))
      await nextTick()
      expect(document.body.textContent).toContain(en.table.noMatches)
    } finally {
      emptyMount.cleanup()
    }
  })
})

describe('TeamPicker', () => {
  test('renders error + Retry state and combobox ARIA attributes', async () => {
    const onRetry = vi.fn()
    const teams: TeamPickerItem[] = []
    const { host, cleanup } = mountWithI18n(() =>
      h(TeamPicker, {
        teams,
        error: new Error('failed'),
        ariaLabel: 'Choose team',
        onRetry,
      }),
    )

    try {
      const btn = host.querySelector<HTMLButtonElement>('button[role="combobox"]')!
      expect(btn.getAttribute('aria-haspopup')).toBe('listbox')
      btn.click()
      await vi.waitFor(() =>
        expect(document.body.querySelector('[data-slot="popover-content"]')).not.toBeNull(),
      )

      const alert = document.body.querySelector('[role="alert"]')
      expect(alert).not.toBeNull()
      expect(alert!.textContent).toContain(en.table.loadFailed)
      expect(document.body.textContent).not.toContain(en.team.noMatch)

      const retryBtn = [...alert!.querySelectorAll('button')].find((b) =>
        b.textContent?.includes(en.common.retry),
      )!
      retryBtn.click()
      expect(onRetry).toHaveBeenCalledTimes(1)
    } finally {
      cleanup()
    }
  })
})
