import { expect, test } from 'vitest'
import { suggestHostSlug } from './hostSlug'

test('suggestHostSlug handles public domains, single-label hosts, IPs, and subdomains', () => {
  expect(suggestHostSlug('https://github.com', 'github')).toBe('github')
  expect(suggestHostSlug('https://www.github.com', 'github')).toBe('github')
  expect(suggestHostSlug('https://gitlab.com', 'gitlab')).toBe('gitlab')
  expect(suggestHostSlug('http://gitea:3000', 'gitea')).toBe('gitea')
  expect(suggestHostSlug('http://localhost:3000', 'gitea')).toBe('localhost')
  expect(suggestHostSlug('http://192.168.1.50:3000', 'gitea')).toBe('gitea')
  expect(suggestHostSlug('http://[::1]:3000', 'gitlab')).toBe('gitlab')
  expect(suggestHostSlug('https://gitlab.corp.example', 'gitlab')).toBe('gitlab-corp')
  expect(suggestHostSlug('https://gitea.corp.example', 'gitea')).toBe('gitea-corp')
  expect(suggestHostSlug('', 'gitea')).toBe('')
  expect(suggestHostSlug('not-a-url', 'gitea')).toBe('')
  expect(suggestHostSlug('ftp://git.example.org', 'gitea')).toBe('')
})

test('suggestHostSlug deduplicates against existing host slugs and caps length at 64', () => {
  expect(suggestHostSlug('https://github.com', 'github', ['github'])).toBe('github-2')
  expect(suggestHostSlug('https://github.com', 'github', ['github', 'github-2'])).toBe('github-3')
  expect(suggestHostSlug('http://10.0.0.5:3000', 'gitea', ['gitea'])).toBe('gitea-2')
  expect(suggestHostSlug('https://gitlab.corp.example', 'gitlab', ['gitlab-corp'])).toBe(
    'gitlab-corp-2',
  )

  const longSub = 'a'.repeat(55)
  const slug = suggestHostSlug(`https://${longSub}.organization.example`, 'gitlab')
  expect(slug.length).toBeLessThanOrEqual(64)
  expect(slug).toMatch(/^[a-z0-9][a-z0-9-]*$/)

  const dedupedLong = suggestHostSlug(`https://${longSub}.organization.example`, 'gitlab', [slug])
  expect(dedupedLong.length).toBeLessThanOrEqual(64)
  expect(dedupedLong).toMatch(/^[a-z0-9][a-z0-9-]*$/)
  expect(dedupedLong).not.toBe(slug)
})
