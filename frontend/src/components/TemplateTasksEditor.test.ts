// @vitest-environment jsdom
import { describe, expect, test } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import { createI18n } from 'vue-i18n'
import { parse } from 'yaml'
import { TooltipProvider } from '@/components/ui/tooltip'
import type { Schemas } from '@/api/client'
import en from '@/i18n/en'
import TemplateTasksEditor from './TemplateTasksEditor.vue'

function mountEditor(initialSource: string, problems: Schemas['Problem'][] = []) {
  const host = document.createElement('div')
  document.body.appendChild(host)
  const source = ref(initialSource)
  const i18n = createI18n({
    legacy: false,
    locale: 'en',
    messages: { en },
  })
  const app = createApp({
    render: () =>
      h(TooltipProvider, null, {
        default: () =>
          h(TemplateTasksEditor, {
            modelValue: source.value,
            'onUpdate:modelValue': (val: string) => {
              source.value = val
            },
            problems,
          }),
      }),
  })
  app.use(i18n)
  app.mount(host)
  return {
    host,
    source,
    cleanup: () => {
      app.unmount()
      host.remove()
    },
  }
}

describe('TemplateTasksEditor', () => {
  test('shows inherited root identity and writes a false override when switched off', async () => {
    const { host, source, cleanup } = mountEditor(`name: Lab
image: nginx
x-defaults: &defaults
  root: true
tasks:
  - <<: *defaults
    name: setup
    command: echo hello
`)
    try {
      const toggle = host.querySelector<HTMLButtonElement>('[role="switch"]')!
      expect(toggle.getAttribute('aria-checked')).toBe('true')
      toggle.click()
      await nextTick()
      expect(toggle.getAttribute('aria-checked')).toBe('false')
      expect(parse(source.value, { merge: true }).tasks[0].root).toBe(false)
    } finally {
      cleanup()
    }
  })

  test('inserts a snippet into an empty document without a phantom task card', async () => {
    const { host, source, cleanup } = mountEditor('')
    try {
      const button = [...host.querySelectorAll('button')].find((b) =>
        b.textContent?.includes(en.template.tasks.snippets.devServer),
      )!
      button.click()
      await nextTick()
      expect(parse(source.value).tasks[0].command).toBe('python3 -m http.server 8000')
      expect(host.querySelectorAll('[data-task-index]')).toHaveLength(1)
    } finally {
      cleanup()
    }
  })

  test('inserts snippets, toggles root warning, and syncs cleanly to YAML', async () => {
    const base = '# keep\nname: Lab\nimage: nginx\nx-extra: 1\n'
    const { host, source, cleanup } = mountEditor(base)
    try {
      const buttons = [...host.querySelectorAll('button')]
      const copyBtn = buttons.find((b) =>
        b.textContent?.includes(en.template.tasks.snippets.copyTemplate),
      )
      const sysBtn = buttons.find((b) =>
        b.textContent?.includes(en.template.tasks.snippets.systemSetup),
      )
      expect(copyBtn).toBeDefined()
      expect(sysBtn).toBeDefined()

      copyBtn!.click()
      await nextTick()
      expect(source.value).toContain('# keep')
      expect(source.value).toContain('x-extra: 1')
      expect(source.value).toContain('name: copy-template')
      expect(source.value).not.toContain('root: true')

      sysBtn!.click()
      await nextTick()
      expect(source.value).toContain('name: system-setup')
      expect(source.value).toContain('root: true')
      expect(host.textContent).toContain(en.template.tasks.rootWarningTitle)
    } finally {
      cleanup()
    }
  })

  test('filters dotted-path diagnostics per task card and locks on invalid YAML', async () => {
    const src = `name: Lab
image: nginx
tasks:
  - name: sys
    root: true
    init: echo 1
  - name: deps
    init: echo 2
`
    const problems: Schemas['Problem'][] = [
      { path: 'tasks.0.root', line: 5, column: 5, message: 'runs as root', severity: 'warning' },
      { path: 'tasks.1', line: 7, column: 3, message: 'task 1 notice', severity: 'error' },
      { path: 'image', line: 2, column: 1, message: 'other error', severity: 'error' },
    ]
    const { host, source, cleanup } = mountEditor(src, problems)
    try {
      const card0 = host.querySelector('[data-task-index="0"]')
      const card1 = host.querySelector('[data-task-index="1"]')
      expect(card0?.textContent).toContain('tasks.0.root')
      expect(card0?.textContent).not.toContain('task 1 notice')
      expect(card0?.textContent).not.toContain('other error')
      expect(card1?.textContent).toContain('task 1 notice')
      expect(card1?.textContent).not.toContain('tasks.0.root')

      // Invalid YAML locks the editor with an alert without corrupting the source.
      source.value = 'name: [broken'
      await nextTick()
      expect(host.textContent).toContain(en.template.tasks.invalidYaml)
      expect(source.value).toBe('name: [broken')
    } finally {
      cleanup()
    }
  })
})
