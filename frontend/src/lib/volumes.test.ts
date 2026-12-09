// @vitest-environment jsdom
import { beforeAll, describe, expect, test } from 'vitest'
import type { Schemas } from '@/api/client'
import { isVolumeOwner, sharedAccess } from '@/composables/volumes'
import { loadLocale } from '@/i18n'
import { boundWorker, hasIncompleteMounts, mountable, normalizeMounts } from './volumes'
import { rules, violation } from './rules'

type Volume = Schemas['VolumeOut']

const baseVolume = (overrides: Partial<Volume> = {}): Volume => ({
  id: 'vol-1',
  name: 'data',
  team_id: 'team-a',
  team_name: 'Lab',
  personal: false,
  created_by: 'user-alice',
  size_mb: 1024,
  capacity_mb: 1024,
  class: 'standard',
  shared: false,
  external: false,
  auto_delete: false,
  archive: null,
  archived_at: null,
  archived_mb: null,
  managed: null as unknown as Volume['managed'],
  phase: 'ready',
  status_code: '',
  status_message: '',
  worker_id: 'worker-1',
  mounts: [],
  shares: [],
  created_at: '2026-01-01T00:00:00Z',
  last_used_at: '2026-01-01T00:00:00Z',
  ...overrides,
})

describe('mountable', () => {
  test('excludes deleting, archived, archiving, and restoring volumes', () => {
    expect(mountable(baseVolume({ phase: 'deleting' }))).toBe(false)
    expect(mountable(baseVolume({ phase: 'archived', archive: 'archived' }))).toBe(false)
    expect(mountable(baseVolume({ phase: 'archiving', archive: 'out' }))).toBe(false)
    expect(mountable(baseVolume({ phase: 'restoring', archive: 'in' }))).toBe(false)
    expect(mountable(baseVolume({ phase: 'ready', archive: 'out' }))).toBe(false)
  })

  test('enforces RWO exclusivity except for same workspace or clone-shared ready volumes', () => {
    const mounted = baseVolume({
      mounts: [
        { workspace_id: 'ws-1', workspace_name: 'a', mount_path: '/data', read_only: false },
      ],
    })
    expect(mountable(mounted, 'ws-1', 'worker-1')).toBe(true)
    expect(mountable(mounted, 'ws-2', 'worker-1')).toBe(false)

    const rwx = baseVolume({
      shared: true,
      mounts: [
        { workspace_id: 'ws-1', workspace_name: 'a', mount_path: '/data', read_only: false },
      ],
    })
    expect(mountable(rwx, 'ws-2', 'worker-1')).toBe(true)

    const cloneShared = baseVolume({
      mounts: [
        { workspace_id: 'ws-1', workspace_name: 'a', mount_path: '/data', read_only: false },
      ],
      shares: [{ team_id: 'team-a', team_name: 'Lab', access: 'clone' }],
    })
    expect(mountable(cloneShared, 'ws-2', 'worker-1')).toBe(true)
    expect(mountable({ ...cloneShared, phase: 'pending' }, 'ws-2', 'worker-1')).toBe(false)
  })

  test('checks worker affinity when both volume and workspace are bound', () => {
    expect(mountable(baseVolume({ worker_id: 'worker-1' }), undefined, 'worker-1')).toBe(true)
    expect(mountable(baseVolume({ worker_id: 'worker-1' }), undefined, 'worker-2')).toBe(false)
    expect(mountable(baseVolume({ worker_id: null }), undefined, 'worker-2')).toBe(true)
    expect(mountable(baseVolume({ worker_id: 'worker-1' }), undefined, null)).toBe(true)
  })
})

describe('boundWorker', () => {
  test('returns the worker of the first picked bound volume', () => {
    const volumes = [
      baseVolume({ id: 'v1', worker_id: null }),
      baseVolume({ id: 'v2', worker_id: 'worker-2' }),
    ]
    expect(boundWorker(volumes, ['v1'])).toBeUndefined()
    expect(boundWorker(volumes, ['v1', 'v2'])).toBe('worker-2')
  })
})

describe('isVolumeOwner and sharedAccess', () => {
  test('distinguishes creator, team admin, regular member, viewer, and platform manager', () => {
    const vol = baseVolume({
      team_id: 'team-a',
      created_by: 'user-alice',
      shares: [{ team_id: 'team-a', team_name: 'Lab', access: 'clone' }],
    })

    expect(isVolumeOwner(vol, { userId: 'user-alice', teamRole: 'member' })).toBe(true)
    expect(isVolumeOwner(vol, { userId: 'user-admin', teamRole: 'admin' })).toBe(true)
    expect(isVolumeOwner(vol, { userId: 'user-bob', teamRole: 'member' })).toBe(false)
    expect(isVolumeOwner(vol, { userId: 'user-bob', teamRole: 'viewer' })).toBe(false)
    expect(isVolumeOwner(vol, { userId: 'user-ops', manageAll: true })).toBe(true)

    // Legacy volume with no creator is owned by team members, not outsiders or viewers.
    const legacy = baseVolume({ created_by: null })
    expect(isVolumeOwner(legacy, { userId: 'user-bob', teamRole: 'member' })).toBe(true)
    expect(isVolumeOwner(legacy, { userId: 'user-bob', teamRole: 'viewer' })).toBe(false)
    expect(isVolumeOwner(legacy, { userId: 'user-bob', teamRole: undefined })).toBe(false)

    // Direct owners bypass same-team share restrictions; other team members follow the share.
    expect(
      sharedAccess(vol, 'team-a', { userId: 'user-alice', teamRole: 'member' }),
    ).toBeUndefined()
    expect(sharedAccess(vol, 'team-a', { userId: 'user-admin', teamRole: 'admin' })).toBeUndefined()
    expect(sharedAccess(vol, 'team-a', { userId: 'user-bob', teamRole: 'member' })).toBe('clone')
  })

  test('applies cross-team shares regardless of creator in the other team', () => {
    const vol = baseVolume({
      team_id: 'team-a',
      created_by: 'user-alice',
      shares: [{ team_id: 'team-b', team_name: 'Other', access: 'ro' }],
    })
    expect(sharedAccess(vol, 'team-b', { userId: 'user-alice', teamRole: 'owner' })).toBe('ro')
    expect(sharedAccess(vol, 'team-c', { userId: 'user-bob', teamRole: 'member' })).toBeUndefined()
  })
})

describe('normalizeMounts and subPath rule', () => {
  beforeAll(async () => {
    await loadLocale('en')
  })

  test('normalizeMounts omits empty sub_path and filters blank volume rows', () => {
    expect(
      normalizeMounts([
        { volume_id: '', mount_path: '/empty', sub_path: 'ignored', read_only: false },
        { volume_id: 'v1', mount_path: '/data', sub_path: '', read_only: false },
        { volume_id: 'v1', mount_path: '/lab', sub_path: 'cs101/lab1/stu42', read_only: true },
      ]),
    ).toEqual([
      { volume_id: 'v1', mount_path: '/data', read_only: false },
      { volume_id: 'v1', mount_path: '/lab', sub_path: 'cs101/lab1/stu42', read_only: true },
    ])
  })

  test('hasIncompleteMounts flags blank volume rows so submit does not silently drop them', () => {
    expect(hasIncompleteMounts([])).toBe(false)
    expect(
      hasIncompleteMounts([
        { volume_id: 'v1', mount_path: '/data', sub_path: '', read_only: false },
      ]),
    ).toBe(false)
    expect(
      hasIncompleteMounts([
        { volume_id: 'v1', mount_path: '/data', sub_path: '', read_only: false },
        { volume_id: '', mount_path: '/data1', sub_path: '', read_only: false },
      ]),
    ).toBe(true)
  })

  test('rules.subPath accepts clean relative paths and rejects traversal and invalid characters', () => {
    for (const valid of ['', 'a', 'cs101/lab-1/stu_42', 'dir.v2/sub', 'a..b/c']) {
      expect(violation(valid, rules.subPath)).toBeUndefined()
    }
    for (const invalid of [
      '/',
      '/etc',
      'a/',
      '.',
      '..',
      '../sibling',
      'a/../b',
      'a/./b',
      'a//b',
      'a\\b',
      'a,ro',
      'a b',
      'a\tb',
      'a\x00b',
      'a'.repeat(513),
    ]) {
      expect(violation(invalid, rules.subPath)).toBeTruthy()
    }
  })
})
