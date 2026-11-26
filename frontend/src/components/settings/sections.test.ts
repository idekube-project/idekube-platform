// @vitest-environment jsdom
import { readdir } from 'node:fs/promises'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { expect, test } from 'vitest'
import { placeOf } from './sections'
import { ownerOf } from './text'

// The settings page shows every section it lists, those the backend's tests
// describe, by an icon of its own: a section left out of the platform's
// table, and of its module's definition, would sit among the plugins.
test('every settings section has an icon', async () => {
  const golden = resolve(
    dirname(fileURLToPath(import.meta.url)),
    '../../../../backend/tests/testdata/settings',
  )
  const listed = (await readdir(golden))
    .map((file) => file.replace(/\.json$/, ''))
    .filter((name) => name !== 'plugins' && !ownerOf(name)?.settings?.page)
  expect(listed.filter((name) => !placeOf(name).icon)).toEqual([])
})
