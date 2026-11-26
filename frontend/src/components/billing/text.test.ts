import { expect, test } from 'vitest'
import { expiryPayload, parseRelativeSpec } from './text'

test('parseRelativeSpec parses valid relative durations and rejects malformed ones', () => {
  expect(parseRelativeSpec('24h')).toEqual({ amount: 24, unit: 'h' })
  expect(parseRelativeSpec('7d')).toEqual({ amount: 7, unit: 'd' })
  expect(parseRelativeSpec('2W')).toEqual({ amount: 2, unit: 'w' })
  expect(parseRelativeSpec(' 3m ')).toEqual({ amount: 3, unit: 'm' })
  expect(parseRelativeSpec('1y')).toEqual({ amount: 1, unit: 'y' })
  expect(parseRelativeSpec('')).toBeNull()
  expect(parseRelativeSpec('0d')).toBeNull()
  expect(parseRelativeSpec('7x')).toBeNull()
  expect(parseRelativeSpec('-5d')).toBeNull()
})

test('expiryPayload sends at most one field and omits empty values', () => {
  expect(expiryPayload({})).toEqual({})
  expect(expiryPayload({ expires_in: '30d' })).toEqual({ expires_in: '30d' })
  expect(expiryPayload({ expires_at: '2026-12-01T00:00:00.000Z' })).toEqual({
    expires_at: '2026-12-01T00:00:00.000Z',
  })
  expect(expiryPayload({ expires_in: '30d', expires_at: '2026-12-01T00:00:00.000Z' })).toEqual({
    expires_at: '2026-12-01T00:00:00.000Z',
  })
})
