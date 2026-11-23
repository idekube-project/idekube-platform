import { expect, test } from 'vitest'
import { SCALES } from './units'

// What the settings forms show comes from the backend's schemas, whose
// golden files hold every unit a setting is of.
const schemas = import.meta.glob('../../../backend/tests/testdata/settings/*.json', {
  eager: true,
  import: 'default',
})

test('every unit a setting is of has its scales', () => {
  const units = new Set<string>()
  const walk = (node: unknown) => {
    if (Array.isArray(node)) node.forEach(walk)
    else if (node && typeof node === 'object')
      for (const [key, value] of Object.entries(node)) {
        if (key === 'x-unit' && typeof value === 'string') units.add(value)
        walk(value)
      }
  }
  Object.values(schemas).forEach(walk)
  expect(units.size).toBeGreaterThan(0)
  expect([...units].filter((unit) => !(unit in SCALES))).toEqual([])
})
