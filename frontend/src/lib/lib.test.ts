import { expect, test } from 'vitest'
import en from '@/i18n/en'
import fr from '@/i18n/fr'
import zh from '@/i18n/zh'
import { cores, duration, gbToMb, mbToGb, relativeTime, size } from './format'
import { allows } from './permissions'
import { changes, fieldKind, fields, type JsonSchema } from './schemaForm'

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
    Quota: { type: 'object', properties: { cpu_m: { type: 'integer' } } },
    Provider: { type: 'object', properties: { name: { type: 'string' } } },
  },
  required: ['domain'],
  properties: {
    domain: { type: 'string', title: 'Domain' },
    secret: { type: 'string', format: 'password' },
    ttl: { type: 'integer' },
    ratio: { type: 'number' },
    enabled: { type: 'boolean' },
    scheme: { type: 'string', enum: ['http', 'https'] },
    pull_secrets: { type: 'array', items: { type: 'string' } },
    mirrors: { type: 'object', additionalProperties: { type: 'string' } },
    default_quota: { $ref: '#/$defs/Quota' },
    providers: { type: 'array', items: { $ref: '#/$defs/Provider' } },
    filter: { type: 'object', additionalProperties: true },
    modes: { type: 'array', items: { type: 'string', enum: ['a', 'b'] } },
  },
}

test('schema properties map to form controls, complex ones to JSON', () => {
  expect(Object.fromEntries(fields(schema).map(({ key, kind }) => [key, kind]))).toEqual({
    domain: 'string',
    secret: 'secret',
    ttl: 'integer',
    ratio: 'number',
    enabled: 'boolean',
    scheme: 'enum',
    pull_secrets: 'list',
    mirrors: 'map',
    default_quota: 'json',
    providers: 'json',
    filter: 'json',
    modes: 'json',
  })
  expect(fields(schema)[0]).toMatchObject({ title: 'Domain', required: true })
  expect(fields(schema)[5]).toMatchObject({ title: 'scheme', options: ['http', 'https'] })
  expect(fieldKind({})).toBe('json')
})

test('only changed top-level fields are sent, so untouched secrets stay masked', () => {
  const original = { domain: 'a', secret: '**********', mirrors: { x: 'y' }, list: [1] }
  expect(changes(original, structuredClone(original))).toEqual({})
  expect(changes(original, { ...original, domain: 'b', mirrors: { x: 'z' } })).toEqual({
    domain: 'b',
    mirrors: { x: 'z' },
  })
})

const keys = (messages: object, prefix = ''): string[] =>
  Object.entries(messages).flatMap(([key, value]) =>
    typeof value === 'string' ? [prefix + key] : keys(value, `${prefix}${key}.`),
  )

test('every locale translates every message', () => {
  expect(keys(zh)).toEqual(keys(en))
  expect(keys(fr)).toEqual(keys(en))
})
