import { describe, expect, test } from 'vitest'
import {
  CUSTOM_MOUNT,
  displayCloneDir,
  effectiveCloneDir,
  isGitHubRepo,
  joinCloneDir,
  repoNameFromUrl,
  splitCloneDir,
  stepNameForClone,
  writableMounts,
} from './mounts'

describe('git mount path helpers', () => {
  const mounts = [
    { path: '/data', name: 'datasets' },
    { path: '/mnt/data/', name: 'shared' },
    { path: '/readonly', name: 'ro', readOnly: true },
  ]

  test('filters out read-only and duplicate mounts', () => {
    expect(writableMounts([...mounts, { path: '/data/' }, { path: '/' }])).toEqual([
      { path: '/data', name: 'datasets' },
      { path: '/mnt/data', name: 'shared' },
    ])
  })

  test('splits relative, mounted, and custom absolute paths', () => {
    const clean = writableMounts(mounts)
    expect(splitCloneDir('', clean)).toEqual({ mount: '', sub: '' })
    expect(splitCloneDir('projects/app', clean)).toEqual({ mount: '', sub: 'projects/app' })
    expect(splitCloneDir('/mnt/data/app', clean)).toEqual({ mount: '/mnt/data', sub: 'app' })
    expect(splitCloneDir('/mnt/data/team/app/', clean)).toEqual({
      mount: '/mnt/data',
      sub: 'team/app',
    })
    expect(splitCloneDir('/workspace/app', clean)).toEqual({
      mount: CUSTOM_MOUNT,
      sub: '/workspace/app',
    })
  })

  test('joins mount choice and subdirectory, deriving repo name when sub is empty', () => {
    const url = 'https://github.com/org/my-repo.git'
    expect(joinCloneDir('', '', url)).toBe('')
    expect(joinCloneDir('', 'projects/my-repo', url)).toBe('projects/my-repo')
    expect(joinCloneDir('/mnt/data', '', url)).toBe('/mnt/data/my-repo')
    expect(joinCloneDir('/mnt/data', 'team/app', url)).toBe('/mnt/data/team/app')
    expect(joinCloneDir('/mnt/data', '', '')).toBe('')
    expect(joinCloneDir(CUSTOM_MOUNT, '/workspace/app/', url)).toBe('/workspace/app')
  })

  test('formats display path and sidecar step name for relative and absolute targets', () => {
    const url = 'https://github.com/org/starter.git'
    expect(repoNameFromUrl(url)).toBe('starter')
    expect(effectiveCloneDir({ url })).toBe('starter')
    expect(displayCloneDir({ url })).toBe('~/starter')
    expect(displayCloneDir({ url, dir: 'work/app' })).toBe('~/work/app')
    expect(displayCloneDir({ url, dir: '/mnt/data/app' })).toBe('/mnt/data/app')
    expect(stepNameForClone({ url })).toBe('git-starter')
    expect(stepNameForClone({ url, dir: '/mnt/data/app' })).toBe('git--mnt-data-app')
  })

  test('detects github.com and configured GitHub Enterprise hosts', () => {
    const accounts = [
      { host: 'https://ghe.corp.example', provider: 'ghe' },
      { host: 'https://gitlab.corp.example', provider: 'gl' },
    ]
    const providers = [
      { name: 'ghe', kind: 'github' },
      { name: 'gl', kind: 'gitlab' },
    ]
    expect(isGitHubRepo('https://github.com/org/repo.git', accounts, providers)).toBe(true)
    expect(isGitHubRepo('https://ghe.corp.example/org/repo.git', accounts, providers)).toBe(true)
    expect(isGitHubRepo('https://gitlab.corp.example/org/repo.git', accounts, providers)).toBe(
      false,
    )
    expect(isGitHubRepo('not-a-url', accounts, providers)).toBe(false)
  })
})
