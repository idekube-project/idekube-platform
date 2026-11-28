import { expect, test } from 'vitest'
import { isSafeLmsUrl } from './deepLink'

test('accepts same-origin http(s) URLs matching the registered LMS platform', () => {
  expect(
    isSafeLmsUrl(
      'https://canvas.example.edu/courses/42/deep_link/return?token=abc',
      'https://canvas.example.edu',
    ),
  ).toBe(true)
  expect(
    isSafeLmsUrl('http://canvas.local:3000/lti/return', 'http://canvas.local:3000/api/v1'),
  ).toBe(true)
})

test('rejects dangerous schemes, cross-origin URLs, userinfo, and missing base URL', () => {
  const base = 'https://canvas.example.edu'
  expect(isSafeLmsUrl('javascript:alert(1)', base)).toBe(false)
  expect(isSafeLmsUrl('data:text/html,<script>alert(1)</script>', base)).toBe(false)
  expect(isSafeLmsUrl('https://evil.example.com/return', base)).toBe(false)
  expect(isSafeLmsUrl('https://canvas.example.edu.evil.com/return', base)).toBe(false)
  expect(isSafeLmsUrl('http://canvas.example.edu/return', base)).toBe(false)
  expect(isSafeLmsUrl('https://canvas.example.edu:8443/return', base)).toBe(false)
  expect(isSafeLmsUrl('https://user:pass@canvas.example.edu/return', base)).toBe(false)
  expect(isSafeLmsUrl('/relative/path', base)).toBe(false)
  expect(isSafeLmsUrl('https://canvas.example.edu/return', '')).toBe(false)
  expect(isSafeLmsUrl('https://canvas.example.edu/return', undefined)).toBe(false)
  expect(isSafeLmsUrl('', base)).toBe(false)
})
