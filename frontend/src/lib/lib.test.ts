// @vitest-environment jsdom
import { beforeAll, describe, expect, test } from 'vitest'
import { i18n, loadLocale } from '@/i18n'
import { cores, duration, gbToMb, mbToGb, relativeTime, size } from './format'
import { allows } from './permissions'
import { rules, violation } from './rules'
import { blank, changes, fields, shown, type JsonSchema } from './schemaForm'

test('permission check honours the wildcard and exact grants only', () => {
  expect(allows(['*'], 'settings:write')).toBe(true)
  expect(allows(['user:read'], 'user:read')).toBe(true)
  expect(allows(['user:read'], 'user:write')).toBe(false)
  expect(allows([], 'workspace:manage')).toBe(false)
  expect(allows(['billing:quota'], ['billing:read', 'billing:quota'])).toBe(true)
  expect(allows(['user:read'], ['billing:read', 'billing:quota'])).toBe(false)
  expect(allows(['*'], ['billing:read', 'billing:quota'])).toBe(true)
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
    modes: 'multiselect',
  })
  const byKey = Object.fromEntries(all.map((field) => [field.key, field]))
  expect(byKey.ttl).toMatchObject({ unit: 'seconds', advanced: true })
  expect(byKey.domain).toMatchObject({ title: 'Domain', required: true })
  expect(byKey.scheme).toMatchObject({ title: 'scheme', options: ['http', 'https'] })
  expect(byKey.modes).toMatchObject({ kind: 'multiselect', options: ['a', 'b'] })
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

test('only changed top-level fields are sent, so untouched secrets stay masked', () => {
  const original = { domain: 'a', secret: '**********', mirrors: { x: 'y' }, list: [1] }
  expect(changes(original, structuredClone(original))).toEqual({})
  expect(changes(original, { ...original, domain: 'b', mirrors: { x: 'z' } })).toEqual({
    domain: 'b',
    mirrors: { x: 'z' },
  })
})

describe('rules', () => {
  beforeAll(() => loadLocale('en'))

  test('a value is told what is wrong with it under its rule, an empty one nothing', () => {
    const t = i18n.global.t
    expect(violation('', rules.label)).toBeUndefined()
    expect(violation('gpu-a100', rules.label)).toBeUndefined()
    expect(violation('GPU', rules.label)).toBe(t('form.rules.label'))
    expect(violation('a-', rules.label)).toBe(t('form.rules.label'))
    expect(violation('a'.repeat(64), rules.label)).toBe(t('form.tooLong', { n: 63 }))
    expect(violation('ada.admin@lab', rules.username)).toBeUndefined()
    expect(violation('/data dir', rules.absolutePath)).toBe(t('form.rules.absolutePath'))
    expect(violation('Fly-Client-IP', { pattern: '^([A-Za-z0-9-]+)?$' })).toBeUndefined()
    expect(violation('Bad Header', { pattern: '^([A-Za-z0-9-]+)?$' })).toBe(
      t('form.rules.httpHeader'),
    )
    expect(violation('pvc-assets', rules.claimName)).toBeUndefined()
    expect(violation('data.shared-1', rules.claimName)).toBeUndefined()
    expect(violation('vol-abc1234567', rules.claimName)).toBe(t('form.rules.claimNamePrefix'))
    expect(violation('BadName', rules.claimName)).toBe(t('form.rules.claimName'))
    expect(violation('a..b', rules.claimName)).toBe(t('form.rules.claimName'))
    expect(violation('a'.repeat(254), rules.claimName)).toBe(t('form.tooLong', { n: 253 }))
  })
})
