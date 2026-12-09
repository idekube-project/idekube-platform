// @vitest-environment jsdom
import { describe, expect, test, vi } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import { createI18n } from 'vue-i18n'
import en from '@/i18n/en'
import DataTable from './DataTable.vue'

interface Row {
  id: string
  name: string
  selectable?: boolean
}

function mountTable(options: {
  rows: Row[] | undefined
  error?: unknown
  filtered?: boolean
  selectable?: boolean
  selected?: string[]
  canSelect?: (row: Row) => boolean
  withEmptySlot?: boolean
  withActions?: boolean
}) {
  const host = document.createElement('div')
  document.body.appendChild(host)
  const page = ref(1)
  const selected = ref<string[]>(options.selected ?? [])
  const onRetry = vi.fn()
  const i18n = createI18n({ legacy: false, locale: 'en', messages: { en } })

  const slots: Record<string, unknown> = {
    'cell-name': ({ row }: { row: Row }) => row.name,
  }
  if (options.withEmptySlot) {
    slots.empty = () => h('p', 'Custom empty')
  }
  if (options.withActions) {
    slots.actions = () => h('button', { type: 'button', 'data-state': 'open' }, 'Menu')
  }

  const app = createApp({
    render: () =>
      h(
        DataTable as never,
        {
          columns: [{ key: 'name', label: 'Name' }],
          rows: options.rows,
          rowKey: (row: Row) => row.id,
          rowLabel: (row: Row) => row.name,
          total: options.rows?.length ?? 0,
          pageSize: 20,
          error: options.error,
          filtered: options.filtered,
          selectable: options.selectable,
          canSelect: options.canSelect,
          page: page.value,
          'onUpdate:page': (v: number) => (page.value = v),
          selected: selected.value,
          'onUpdate:selected': (v: string[]) => (selected.value = v),
          onRetry,
        },
        slots,
      ),
  })
  app.use(i18n)
  app.mount(host)
  return {
    host,
    selected,
    onRetry,
    cleanup: () => {
      app.unmount()
      host.remove()
    },
  }
}

describe('DataTable', () => {
  test('shows inline error + retry banner when refetch fails while stale rows exist', async () => {
    const { host, onRetry, cleanup } = mountTable({
      rows: [{ id: '1', name: 'Row One' }],
      error: new Error('network down'),
    })
    try {
      const alert = host.querySelector('[role="alert"]')
      expect(alert).not.toBeNull()
      expect(alert!.textContent).toContain(en.table.refreshFailed)
      expect(host.textContent).toContain('Row One')

      const retryBtn = [...alert!.querySelectorAll('button')].find((b) =>
        b.textContent?.includes(en.common.retry),
      )!
      retryBtn.click()
      await nextTick()
      expect(onRetry).toHaveBeenCalledTimes(1)
    } finally {
      cleanup()
    }
  })

  test('renders default empty fallback when rows is empty and no #empty slot is given', () => {
    const { host, cleanup } = mountTable({ rows: [] })
    try {
      expect(host.textContent).toContain(en.table.empty)
    } finally {
      cleanup()
    }
  })

  test('disables select-all checkbox when 0 rows are selectable', () => {
    const { host, cleanup } = mountTable({
      rows: [{ id: '1', name: 'Locked', selectable: false }],
      selectable: true,
      canSelect: (r) => !!r.selectable,
    })
    try {
      const selectAll = host.querySelector<HTMLButtonElement>(
        `[aria-label="${en.table.selectAll}"]`,
      )!
      expect(selectAll).not.toBeNull()
      expect(selectAll.hasAttribute('disabled') || selectAll.dataset.disabled !== undefined).toBe(
        true,
      )
    } finally {
      cleanup()
    }
  })

  test('immediately prunes stale selected IDs on mount and when not selectable', async () => {
    const first = mountTable({
      rows: [{ id: '2', name: 'Current' }],
      selectable: true,
      selected: ['stale-1', '2'],
    })
    try {
      await nextTick()
      expect(first.selected.value).toEqual(['2'])
    } finally {
      first.cleanup()
    }

    const second = mountTable({
      rows: [{ id: '2', name: 'Review Row' }],
      selectable: false,
      selected: ['2'],
    })
    try {
      await nextTick()
      expect(second.selected.value).toEqual([])
      expect(second.host.querySelector('[role="region"]')).toBeNull()
    } finally {
      second.cleanup()
    }
  })

  test('keeps desktop row actions visible when a nested trigger has data-state=open', () => {
    const { host, cleanup } = mountTable({
      rows: [{ id: '1', name: 'Row One' }],
      withActions: true,
    })
    try {
      const actionMenuTrigger = host.querySelector('[data-state="open"]')!
      const actionsWrapper = actionMenuTrigger.parentElement!
      expect(actionsWrapper.className).toContain('pointer-fine:has-[[data-state=open]]:opacity-100')
    } finally {
      cleanup()
    }
  })
})
