// The platform defends itself: security headers and a CSP the UI runs under,
// guessing budgets, audit export, and Turnstile, in Chinese.
import { readFileSync } from 'node:fs'
import type { Page } from '@playwright/test'
import { administrator } from '../lib/accounts.ts'
import { expect, test } from '../lib/fixtures'

const signIn = async (page: Page, username: string, password: string) => {
  await page.goto('/login')
  await page.getByLabel('用户名').fill(username)
  await page.getByLabel('密码').fill(password)
  await page.getByRole('button', { name: '登录', exact: true }).click()
}

test(
  'the platform enforces security headers, CSP, sign-in lockouts and audit export',
  { tag: ['@core'] },
  async ({ platform, admin }) => {
    const frank = await platform.user('frank')
    const zh = { locale: 'zh-CN' }
    const operator = await platform.page(administrator.username, administrator.password, {
      ...zh,
      acceptDownloads: true,
    })
    const visitor = platform.watch(await (await platform.context(zh)).newPage())

    await test.step('pages and the API carry their security headers', async () => {
      const login = await admin.api.get('/login')
      expect(login.headers()['content-security-policy']).toContain("frame-ancestors 'none'")
      const meta = await admin.api.get('/v1/meta')
      expect(meta.headers()).toMatchObject({
        'x-content-type-options': 'nosniff',
        'cache-control': 'no-store',
        'x-frame-options': 'DENY',
      })
      expect(meta.headers()['x-request-id']).toBeTruthy()
    })

    await test.step('the UI runs under the CSP without violations', async () => {
      const violations: string[] = []
      await operator.exposeFunction('reportCspViolation', (v: string) => violations.push(v))
      await operator.addInitScript(() => {
        document.addEventListener('securitypolicyviolation', (e) => {
          ;(window as unknown as { reportCspViolation: (v: string) => void }).reportCspViolation(
            `${e.violatedDirective}: ${e.blockedURI}`,
          )
        })
      })
      for (const path of ['/', '/profile?tab=security', '/settings', '/teams', '/audit', '/templates/new']) {
        await operator.goto(path)
        await operator.waitForLoadState('networkidle')
      }
      await operator.locator('.cm-content').first().waitFor()
      expect(violations, 'CSP violations').toEqual([])
    })

    await test.step('guessing a password makes the account wait', async () => {
      for (let i = 0; i < 5; i++) {
        await signIn(visitor, frank.username, 'wrong-password')
        await visitor.getByText('用户名或密码错误').waitFor()
      }
      await signIn(visitor, frank.username, frank.password)
      await visitor.getByText('失败次数过多').waitFor()
    })

    await test.step('an administrator sees the block and lifts it', async () => {
      await operator.goto(`/users/${frank.id}/edit`)
      await operator.getByText('密码或验证码错误次数过多').waitFor()
      await operator.getByRole('button', { name: '解除登录限制' }).click()
      await operator.getByText('已可以重新登录').waitFor()
      await signIn(visitor, frank.username, frank.password)
      await visitor.waitForURL((url) => url.pathname === '/')
    })

    await test.step('the audit log is exported', async () => {
      await operator.goto('/audit?action=user.')
      const [download] = await Promise.all([
        operator.waitForEvent('download'),
        operator.getByRole('button', { name: '导出' }).click(),
      ])
      const records = readFileSync((await download.path())!, 'utf8')
        .trim()
        .split('\n')
        .map((line) => JSON.parse(line))
      expect(records.some((r) => r.action === 'user.unblock' && r.detail.username === frank.username)).toBe(true)
    })
  },
)

test(
  'Turnstile challenges sign-in against Cloudflare',
  { tag: ['@core', '@extended', '@internet'] },
  async ({ platform, admin }) => {
    const frank = await platform.user('frank')
    const zh = { locale: 'zh-CN' }
    // Cloudflare's testing keys: the first secret always passes, the second never.
    const challenged = async (secret: string) => {
      await admin.patch('/v1/settings/security', {
        captcha: {
          provider: 'turnstile',
          mode: 'always',
          turnstile: { site_key: '1x00000000000000000000AA', secret_key: secret },
        },
      })
      const page = platform.watch(await (await platform.context(zh)).newPage())
      await page.goto('/login')
      await page.getByLabel('用户名').fill(frank.username)
      await page.getByLabel('密码').fill(frank.password)
      await page.waitForFunction(() => !document.querySelector<HTMLButtonElement>('button[type=submit]')?.disabled)
      await page.getByRole('button', { name: '登录', exact: true }).click()
      return page
    }
    await platform.settings('security', { captcha: null })

    await test.step('Turnstile challenges sign-in', async () => {
      const page = await challenged('1x0000000000000000000000000000000AA')
      await page.waitForURL((url) => url.pathname === '/')
    })

    await test.step('a challenge Cloudflare refuses is not passed', async () => {
      const page = await challenged('2x0000000000000000000000000000000AA')
      await page.getByText('人机验证未通过').waitFor()
      await admin.patch('/v1/settings/security', { captcha: null })
    })
  },
)
