import { readdirSync, readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { beforeAll, expect, test, vi } from 'vitest'
import { loadLocale } from '@/i18n'
import { cores, dateTime, duration, gbToMb, mbToGb, relativeTime, size } from './format'
import { allows } from './permissions'
import { rules, violation } from './rules'
import { blank, changes, fields, shown, type JsonSchema } from './schemaForm'
import { SCALES, scaleOf } from './units'

test('permission check honours the wildcard and exact grants only', () => {
  expect(allows(['*'], 'settings:write')).toBe(true)
  expect(allows(['user:read'], 'user:read')).toBe(true)
  expect(allows(['user:read'], 'user:write')).toBe(false)
  expect(allows([], 'workspace:manage')).toBe(false)
})

test('units are formatted for people', () => {
  expect(cores(2000)).toBe('2')
  expect(cores(250)).toBe('0.25')
  expect(size(512)).toBe('512 MiB')
  expect(size(4096)).toBe('4 GiB')
  expect(size(1536)).toBe('1.5 GiB')
  expect(size(2 * 1024 * 1024)).toBe('2 TiB')
  expect(duration(3600)).toBe('1 hr')
  expect(duration(5400)).toBe('1 hr 30 min')
  expect(duration(0)).toBe('0 sec')
  expect(gbToMb(mbToGb(10240))).toBe(10240)
  expect(mbToGb(128)).toBe(0.13)
})

test('relative time picks the largest fitting unit', () => {
  const now = Date.parse('2026-01-02T00:00:00Z')
  expect(relativeTime('2026-01-01T22:00:00Z', 'en', now)).toBe('2 hr. ago')
  expect(relativeTime('2025-12-30T00:00:00Z', 'en', now)).toBe('3 days ago')
  expect(relativeTime('2026-01-02T00:00:00Z', 'en', now)).toBe('now')
})

const schema: JsonSchema = {
  $defs: {
    Quota: { type: 'object', properties: { cpu_m: { type: 'integer', 'x-unit': 'millicores' } } },
    Provider: {
      type: 'object',
      properties: {
        name: { type: 'string' },
        scopes: { type: 'array', items: { type: 'string' } },
      },
    },
    Allowance: {
      type: 'object',
      properties: {
        period: { type: 'string', enum: ['day', 'week'] },
        credits: { type: 'number' },
      },
    },
  },
  required: ['domain'],
  'x-order': ['ttl', 'domain'],
  properties: {
    domain: { type: 'string', title: 'Domain' },
    secret: { type: 'string', format: 'password' },
    ttl: { type: 'integer', 'x-unit': 'seconds', 'x-advanced': true },
    ratio: { type: 'number' },
    enabled: { type: 'boolean' },
    scheme: { type: 'string', enum: ['http', 'https'] },
    key: { type: 'string', 'x-when': { scheme: ['https'] } },
    pull_secrets: { type: 'array', items: { type: 'string' } },
    mirrors: { type: 'object', additionalProperties: { type: 'string' } },
    prices: { type: 'object', additionalProperties: { type: 'number' } },
    default_quota: { $ref: '#/$defs/Quota' },
    providers: { type: 'array', items: { $ref: '#/$defs/Provider' } },
    allowances: { type: 'array', items: { $ref: '#/$defs/Allowance' } },
    filter: { type: 'object', additionalProperties: true },
    modes: { type: 'array', items: { type: 'string', enum: ['a', 'b'] } },
  },
}

test('schema properties map to form controls, in the order the backend gives', () => {
  const all = fields(schema)
  expect(all.map(({ key }) => key).slice(0, 3)).toEqual(['ttl', 'domain', 'secret'])
  expect(Object.fromEntries(all.map(({ key, kind }) => [key, kind]))).toEqual({
    ttl: 'integer',
    domain: 'string',
    secret: 'secret',
    ratio: 'number',
    enabled: 'boolean',
    scheme: 'enum',
    key: 'string',
    pull_secrets: 'list',
    mirrors: 'map',
    prices: 'map',
    default_quota: 'object',
    providers: 'objects',
    allowances: 'objects',
    filter: 'code',
    modes: 'code',
  })
  const byKey = Object.fromEntries(all.map((field) => [field.key, field]))
  expect(byKey.ttl).toMatchObject({ unit: 'seconds', advanced: true })
  expect(byKey.domain).toMatchObject({ title: 'Domain', required: true })
  expect(byKey.scheme).toMatchObject({ title: 'scheme', options: ['http', 'https'] })
  expect(byKey.prices).toMatchObject({ numeric: true })
  expect(byKey.default_quota).toMatchObject({ def: 'Quota' })
  // A provider has a list in it; an allowance fits a row.
  expect(byKey.providers).toMatchObject({ def: 'Provider', rows: false })
  expect(byKey.allowances).toMatchObject({ def: 'Allowance', rows: true })
  expect(fields({ properties: { any: {} } })[0]).toMatchObject({ kind: 'code' })
})

test('a field shows only while its siblings say', () => {
  const key = fields(schema).find((field) => field.key === 'key')!
  expect(shown(key, { scheme: 'https' })).toBe(true)
  expect(shown(key, { scheme: 'http' })).toBe(false)
})

test('a new item holds the empty value of each field', () => {
  expect(blank(schema.$defs!.Allowance!, schema)).toEqual({ period: 'day', credits: 0 })
})

test('a number reads in the largest scale it is a whole number of', () => {
  expect(scaleOf('seconds', 900).name).toBe('minutes')
  expect(scaleOf('seconds', 86400).name).toBe('days')
  expect(scaleOf('seconds', 90).name).toBe('seconds')
  expect(scaleOf('seconds', 0).name).toBe('seconds')
  expect(scaleOf('mebibytes', 51200).name).toBe('gibibytes')
  expect(scaleOf('millicores', 500).name).toBe('cores')
})

test('only changed top-level fields are sent, so untouched secrets stay masked', () => {
  const original = { domain: 'a', secret: '**********', mirrors: { x: 'y' }, list: [1] }
  expect(changes(original, structuredClone(original))).toEqual({})
  expect(changes(original, { ...original, domain: 'b', mirrors: { x: 'z' } })).toEqual({
    domain: 'b',
    mirrors: { x: 'z' },
  })
})

// Every unit a settings section is of has scales to write it in: the
// sections' schemas, as the backend's tests keep them.
test('every unit of a setting is known', () => {
  const dir = resolve('../backend/tests/testdata/settings')
  const schemas = readdirSync(dir).map((name) => readFileSync(resolve(dir, name), 'utf8'))
  expect(schemas.length).toBeGreaterThan(0)
  const units = schemas.flatMap((schema) =>
    [...schema.matchAll(/"x-unit":\s*"(\w+)"/g)].map(([, unit]) => unit!),
  )
  expect(units.filter((unit) => !(unit in SCALES))).toEqual([])
})

beforeAll(() => loadLocale('en'))

test('a value is told what is wrong with it under its rule, an empty one nothing', () => {
  expect(violation('', rules.label)).toBeUndefined()
  expect(violation('gpu-a100', rules.label)).toBeUndefined()
  expect(violation('GPU', rules.label)).toMatch(/Lower-case/)
  expect(violation('a-', rules.label)).toMatch(/Lower-case/)
  expect(violation('a'.repeat(64), rules.label)).toMatch(/63/)
  expect(violation('ada.admin@lab', rules.username)).toBeUndefined()
  expect(violation('/data dir', rules.absolutePath)).toMatch(/absolute/)
})

test('Intl formatters are cached per locale and options', () => {
  const numberSpy = vi.spyOn(Intl, 'NumberFormat')
  const dateSpy = vi.spyOn(Intl, 'DateTimeFormat')
  const relativeSpy = vi.spyOn(Intl, 'RelativeTimeFormat')
  try {
    const now = Date.parse('2026-01-02T00:00:00Z')
    // Warm the cache once for an isolated locale tag so counts are deterministic.
    cores(1000, 'en-GB')
    dateTime('2026-01-02T00:00:00Z', 'en-GB')
    relativeTime('2026-01-01T22:00:00Z', 'en-GB', now)
    numberSpy.mockClear()
    dateSpy.mockClear()
    relativeSpy.mockClear()

    cores(2500, 'en-GB')
    dateTime('2026-01-03T00:00:00Z', 'en-GB')
    relativeTime('2026-01-01T20:00:00Z', 'en-GB', now)
    expect(numberSpy).not.toHaveBeenCalled()
    expect(dateSpy).not.toHaveBeenCalled()
    expect(relativeSpy).not.toHaveBeenCalled()
  } finally {
    numberSpy.mockRestore()
    dateSpy.mockRestore()
    relativeSpy.mockRestore()
  }
})
