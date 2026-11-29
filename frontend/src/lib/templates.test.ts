import { describe, expect, test } from 'vitest'
import { extractTasks, hasRootTasks, patchTasks, rootTasksOf, type TaskDraft } from './templates'

describe('template YAML AST task sync', () => {
  test('preserves comments, key order, x-* fields, plugin sections, and per-task metadata', () => {
    const source = [
      '# Top-level header comment',
      'name: Course Lab',
      'image: ghcr.io/idekube-project/idekube-container-jupyter:v1',
      '# Keep this custom extension',
      'x-course: cs101',
      'git:',
      '  - url: https://git.example.org/org/repo.git',
      'tasks:',
      '  - name: deps',
      '    x-owner: course-team',
      '    init: pip install -r requirements.txt',
      '  - name: system-setup',
      '    root: true',
      '    x-note: pre-start',
      '    init: |-',
      '      set -e',
      '      mkdir -p /etc/idekube',
      'endpoints:',
      '  - name: Jupyter',
      '    path: /jupyter/',
      '',
    ].join('\n')

    const extracted = extractTasks(source)
    expect(extracted.parseError).toBeNull()
    expect(extracted.hasCustomEntrypoint).toBe(false)
    expect(extracted.tasks).toEqual<TaskDraft[]>([
      { name: 'deps', init: 'pip install -r requirements.txt', command: '', root: false },
      { name: 'system-setup', init: 'set -e\nmkdir -p /etc/idekube', command: '', root: true },
    ])

    // Reorder tasks and add a multi-line script to deps while keeping root: false omitted.
    const updated = patchTasks(source, [
      extracted.tasks[1]!,
      {
        name: 'deps',
        init: 'set -e\npip install --user -r requirements.txt',
        command: '',
        root: false,
      },
    ])

    expect(updated).toContain('# Top-level header comment')
    expect(updated).toContain('# Keep this custom extension')
    expect(updated).toContain('x-course: cs101')
    expect(updated).toContain('git:\n  - url: https://git.example.org/org/repo.git')
    expect(updated).toContain('x-owner: course-team')
    expect(updated).toContain('x-note: pre-start')
    expect(updated).toContain('root: true')
    expect(updated).not.toContain('root: false')
    // Multi-line scripts use YAML block literal style.
    expect(updated).toContain(
      'init: |-\n      set -e\n      pip install --user -r requirements.txt',
    )
    // Top-level key order is preserved (tasks stays before endpoints).
    expect(updated.indexOf('tasks:')).toBeLessThan(updated.indexOf('endpoints:'))

    // Roundtrip parses cleanly back to identical TaskDrafts.
    const roundtripped = extractTasks(updated)
    expect(roundtripped.parseError).toBeNull()
    expect(roundtripped.tasks).toEqual<TaskDraft[]>([
      { name: 'system-setup', init: 'set -e\nmkdir -p /etc/idekube', command: '', root: true },
      {
        name: 'deps',
        init: 'set -e\npip install --user -r requirements.txt',
        command: '',
        root: false,
      },
    ])
  })

  test('preserves per-task x-* fields across in-place renames', () => {
    const source = `name: Lab
image: nginx
tasks:
  - name: old-name
    x-tag: keep-me
    init: echo hi
`
    const patched = patchTasks(source, [
      { name: 'new-name', init: 'echo hi', command: '', root: false },
    ])
    expect(patched).toContain('name: new-name')
    expect(patched).toContain('x-tag: keep-me')
  })

  test('removes tasks key cleanly when all tasks are deleted', () => {
    const source = `# keep comment
name: Lab
image: nginx
tasks:
  - name: one
    init: echo 1
`
    const patched = patchTasks(source, [])
    expect(patched).toContain('# keep comment')
    expect(patched).not.toContain('tasks:')
    expect(extractTasks(patched).tasks).toEqual([])
  })

  test('locks visual sync on invalid YAML or non-sequence tasks without mutating source', () => {
    const broken = 'name: [unclosed\nimage: nginx\n'
    const extBroken = extractTasks(broken)
    expect(extBroken.parseError).not.toBeNull()
    expect(patchTasks(broken, [{ name: 'a', init: 'echo 1', command: '', root: false }])).toBe(
      broken,
    )

    const nonSeq = 'name: Lab\nimage: nginx\ntasks: not-a-list\n'
    const extNonSeq = extractTasks(nonSeq)
    expect(extNonSeq.parseError).toBe('tasks must be a YAML sequence')

    const topSeq = '- not\n- a-map\n'
    expect(extractTasks(topSeq).parseError).toBe('template must be a YAML mapping')
    expect(patchTasks(topSeq, [{ name: 'a', init: 'echo 1', command: '', root: false }])).toBe(
      topSeq,
    )
  })

  test('detects custom command entrypoint and root task helpers', () => {
    const withCmd = 'name: Lab\nimage: nginx\ncommand: ["/bin/sh"]\n'
    expect(extractTasks(withCmd).hasCustomEntrypoint).toBe(true)

    const spec = {
      tasks: [
        { name: 'deps', root: false },
        { name: 'sys-a', root: true },
        { name: 'sys-b', root: true },
      ],
    }
    expect(rootTasksOf(spec)).toEqual(['sys-a', 'sys-b'])
    expect(hasRootTasks(spec)).toBe(true)
    expect(rootTasksOf({ tasks: [{ name: 'deps', root: false }] })).toEqual([])
    expect(hasRootTasks(null)).toBe(false)
  })
})
