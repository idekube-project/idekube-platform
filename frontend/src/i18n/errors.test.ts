// @vitest-environment jsdom
import { beforeAll, describe, expect, test } from 'vitest'
import { ApiError } from '@/api/client'
import { i18n, loadLocale } from '.'
import en from './en'
import { bodyText, errorText, fieldErrors } from './errors'
import zh from './zh'

describe('i18n/errors', () => {
  beforeAll(async () => {
    await loadLocale('en')
  })

  test('distinguishes fetch network errors, cancellations, and unknown JS errors', () => {
    expect(errorText(new TypeError('Failed to fetch'))).toBe(en.errors.network)
    expect(errorText(new TypeError('NetworkError when attempting to fetch resource.'))).toBe(
      en.errors.network,
    )
    expect(errorText(new TypeError('Load failed'))).toBe(en.errors.network)

    expect(errorText(new DOMException('User cancelled', 'NotAllowedError'))).toBe(
      en.errors.cancelled,
    )
    expect(errorText(new DOMException('Aborted', 'AbortError'))).toBe(en.errors.cancelled)

    const webauthnWrapped = Object.assign(new Error('ceremony cancelled'), {
      code: 'ERROR_PASSTHROUGH_SEE_CAUSE_PROPERTY',
      cause: new DOMException('Not allowed', 'NotAllowedError'),
    })
    expect(errorText(webauthnWrapped)).toBe(en.errors.cancelled)

    const webauthnAborted = Object.assign(new Error('aborted'), {
      code: 'ERROR_CEREMONY_ABORTED',
    })
    expect(errorText(webauthnAborted)).toBe(en.errors.cancelled)

    expect(errorText(new TypeError('Cannot read properties of undefined'))).toBe(en.errors.unknown)
    expect(errorText(new Error('unexpected failure'))).toBe(en.errors.unknown)
    expect(errorText(null)).toBe(en.errors.unknown)
  })

  test('maps non-JSON HTTP status codes and never returns an empty string', () => {
    expect(errorText(new ApiError('unknown', '', 502))).toBe(en.errors.bad_gateway)
    expect(errorText(new ApiError('unknown', '', 503))).toBe(en.errors.service_unavailable)
    expect(errorText(new ApiError('unknown', '', 504))).toBe(en.errors.gateway_timeout)
    expect(errorText(new ApiError('unknown', '', 413))).toBe(en.errors.request_entity_too_large)
    expect(errorText(new ApiError('unknown', '', 429))).toBe(en.errors.too_many_requests)
    expect(errorText(new ApiError('unknown', '', 400))).toBe(en.errors.bad_request)
    expect(errorText(new ApiError('unknown', '', 418))).toBe(en.errors.unknown)

    expect(bodyText({ code: 'bad_gateway', message: '' })).toBe(en.errors.bad_gateway)
    expect(bodyText({ code: 'payload_too_large', message: '' })).toBe(en.errors.payload_too_large)
    expect(bodyText({ code: 'unknown', message: '' })).toBe(en.errors.unknown)
    expect(bodyText({ code: 'quota_exceeded', message: '' })).toBe(en.errors.unknown)
    expect(bodyText({ code: 'unmapped_code', message: '' })).toBe(en.errors.unknown)
  })

  test('translates dynamic quota_exceeded and member_quota_exceeded family codes', async () => {
    await loadLocale('en')
    expect(errorText(new ApiError('quota_exceeded.gpu:a100', 'gpu:a100 quota exceeded', 422))).toBe(
      'Not enough GPU (a100) quota left.',
    )
    expect(errorText(new ApiError('member_quota_exceeded.gpu:h100', 'raw english', 422))).toBe(
      'You use as much GPU (h100) in this team as each member may.',
    )
    expect(errorText(new ApiError('quota_exceeded.npu:910b', 'raw english', 422))).toBe(
      'Not enough npu:910b quota left.',
    )

    await loadLocale('zh')
    expect(errorText(new ApiError('quota_exceeded.gpu:a100', 'gpu:a100 quota exceeded', 422))).toBe(
      'GPU (a100) 配额不足。',
    )
    expect(errorText(new ApiError('member_quota_exceeded.gpu:a100', 'raw english', 422))).toBe(
      zh.errors.member_quota_exceeded.other.replace('{resource}', 'GPU (a100)'),
    )

    await loadLocale('en')
    expect(i18n.global.locale.value).toBe('en')
  })

  test('fieldErrors extracts Huma validation details and strips location prefixes', () => {
    const err = Object.assign(new ApiError('invalid', 'body.name: too short', 422), {
      details: [
        { location: 'body.template_id', message: 'expected length >= 1' },
        { location: 'body.template_id', message: 'secondary error ignored' },
        { location: 'query.limit', message: 'must be <= 100' },
        { location: 'path.id', message: 'invalid uuid' },
        { location: 'name', message: 'already taken' },
        { location: '', message: 'ignored empty location' },
      ],
    })

    expect(fieldErrors(err)).toEqual({
      template_id: 'expected length >= 1',
      limit: 'must be <= 100',
      id: 'invalid uuid',
      name: 'already taken',
    })
    expect(fieldErrors(new ApiError('invalid', 'no details', 422))).toEqual({})
    expect(fieldErrors(new Error('not an ApiError'))).toEqual({})
  })
})
