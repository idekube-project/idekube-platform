// The platform defends itself: security headers and a CSP the UI runs under,
// guessing budgets, Turnstile, the audit log's export and rate limits, in
// Chinese.
import { readFileSync } from 'node:fs'
import type { Page } from '@playwright/test'
import { administrator } from '../lib/accounts.ts'
import { expect, test, until } from '../lib/fixtures'
import { kubectl } from '../lib/kube'

const signIn = async (page: Page, username: string, password: string) => {
  await page.goto('/login')
  await page.getByLabel('用户名').fill(username)
  await page.getByLabel('密码').fill(password)
  await page.getByRole('button', { name: '登录', exact: true }).click()
}

test('the platform turns away guesses, robots and floods', async ({ platform, admin }) => {
  const frank = await platform.user('frank')
  const zh = { locale: 'zh-CN' }
  const operator = await platform.page(administrator.username, administrator.password, { ...zh, acceptDownloads: true })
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

  await test.step('the UI runs under the CSP', async () => {
    for (const path of ['/', '/templates/new', '/profile?tab=security', '/settings', '/teams', '/audit']) {
      await operator.goto(path)
      await operator.waitForLoadState('networkidle')
    }
    await operator.goto('/templates/new')
    await operator.locator('.cm-content').first().waitFor()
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

  // Cloudflare's testing keys: the first secret always passes, the second never.
  const challenged = async (secret: string) => {
    await admin.patch('/v1/settings/security', {
      turnstile: { mode: 'always', site_key: '1x00000000000000000000AA', secret_key: secret },
    })
    const page = platform.watch(await (await platform.context(zh)).newPage())
    await page.goto('/login')
    await page.getByLabel('用户名').fill(frank.username)
    await page.getByLabel('密码').fill(frank.password)
    await page.waitForFunction(() => !document.querySelector<HTMLButtonElement>('button[type=submit]')?.disabled)
    await page.getByRole('button', { name: '登录', exact: true }).click()
    return page
  }
  await platform.settings('security', { turnstile: null })

  await test.step('Turnstile challenges sign-in', async () => {
    const page = await challenged('1x0000000000000000000000000000000AA')
    await page.waitForURL((url) => url.pathname === '/')
  })

  await test.step('a challenge Cloudflare refuses is not passed', async () => {
    const page = await challenged('2x0000000000000000000000000000000AA')
    await page.getByText('人机验证未通过').waitFor()
    await admin.patch('/v1/settings/security', { turnstile: null })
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

  await test.step('requests over the rate are refused and logged', async () => {
    await platform.settings('security', { address_requests_per_minute: 20 })
    let refused
    for (let i = 0; i < 40 && !refused; i++) {
      const r = await admin.api.get('/v1/meta')
      if (r.status() === 429) refused = r
    }
    // The limit bounds putting it back too: wait for the bucket.
    await until(
      'the limit lifted',
      async () =>
        (
          await admin.api.fetch('/v1/settings/security', {
            method: 'PATCH',
            headers: admin.headers,
            data: { address_requests_per_minute: null },
          })
        ).status() === 200,
    )
    expect(refused, 'a refusal').toBeTruthy()
    const id = refused!.headers()['x-request-id']!
    const logs = kubectl('logs', '-l', 'app.kubernetes.io/component=apiserver', '--tail=5000', '-c', 'apiserver')
    const line = logs.split('\n').find((l) => l.includes(id))
    expect(line, 'the refusal in the request log').toContain('"route":"/v1/meta"')
  })
})
