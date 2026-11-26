// An account's own security, in Chinese: avatar, TOTP, passkeys, API tokens,
// SSH keys, sessions, and an administrator's reset of the second factors.
import { expect, test } from '../lib/fixtures'
import { png, totp } from '../lib/secrets'
import { newKey } from '../lib/ssh'

test(
  'a person secures their account and signs in every way it allows',
  { tag: ['@auth'] },
  async ({ platform, admin }) => {
    const carol = await platform.user('carol')
    const context = await platform.context({ locale: 'zh-CN' })
    const page = platform.watch(await context.newPage())
    const cdp = await context.newCDPSession(page)
    await cdp.send('WebAuthn.enable')
    await cdp.send('WebAuthn.addVirtualAuthenticator', {
      options: {
        protocol: 'ctap2',
        transport: 'internal',
        hasResidentKey: true,
        hasUserVerification: true,
        isUserVerified: true,
      },
    })
    const signIn = async () => {
      await page.goto('/login')
      await page.getByLabel('用户名').fill(carol.username)
      await page.getByLabel('密码').fill(carol.password)
      await page.getByRole('button', { name: '登录', exact: true }).click()
    }
    const signOut = async () => {
      await page.goto('/')
      await page.getByRole('button', { name: new RegExp(carol.username) }).click()
      await page.getByRole('menuitem', { name: '退出登录' }).click()
      await page.waitForURL(/\/login/)
    }
    const home = (url: URL) => url.pathname === '/'

    await test.step('first sign-in', async () => {
      await signIn()
      await page.waitForURL(home)
    })

    await test.step('an avatar', async () => {
      await page.goto('/profile')
      await page
        .locator('input[type=file]')
        .setInputFiles({ name: 'me.png', mimeType: 'image/png', buffer: png(600, 400) })
      await page.locator('[data-sidebar="footer"] img').first().waitFor()
    })

    let secret = ''
    let codes: string[] = []
    await test.step('TOTP, and its recovery codes', async () => {
      await page.goto('/profile?tab=security')
      await page.getByRole('button', { name: '设置', exact: true }).click()
      const confirming = page.getByRole('dialog', { name: '确认是你本人' })
      await confirming.getByLabel('密码').fill(carol.password)
      await confirming.getByRole('button', { name: '确认' }).click()
      await confirming.waitFor({ state: 'detached' })
      const dialog = page.getByRole('dialog')
      secret = (await dialog.locator('code').innerText()).trim()
      await dialog.getByLabel('验证器应用中的验证码').fill(totp(secret))
      await dialog.getByRole('button', { name: '验证', exact: true }).click()
      await page.getByText('保存你的恢复码').waitFor()
      codes = await page.getByRole('dialog').locator('li').allInnerTexts()
      await page.getByRole('button', { name: '我已保存' }).click()
      expect(codes).toHaveLength(10)
    })

    await test.step('a passkey', async () => {
      await page.getByRole('button', { name: '添加通行密钥' }).click()
      await page.getByRole('dialog').getByLabel('名称').fill('Virtual key')
      await page.getByRole('dialog').getByRole('button', { name: '继续' }).click()
      await page.getByText('Virtual key').waitFor()
    })

    await test.step('signing in with the passkey', async () => {
      await signOut()
      await signIn()
      await page.getByText('请用第二验证因素确认是你本人').waitFor()
      await page.getByRole('button', { name: '使用通行密钥或安全密钥' }).click()
      await page.waitForURL(home)
    })

    await test.step('an API token that acts as the account', async () => {
      await page.goto('/profile?tab=developer')
      await page.getByRole('button', { name: '新建令牌' }).click()
      await page.getByRole('dialog').getByLabel('名称').fill('e2e')
      await page.getByRole('dialog').getByRole('button', { name: '创建' }).click()
      // Another way in asks who it is again: here with the passkey.
      const confirming = page.getByRole('dialog', { name: '确认是你本人' })
      await confirming.getByRole('button', { name: '通行密钥' }).click()
      await confirming.getByRole('button', { name: '确认' }).click()
      await confirming.waitFor({ state: 'detached' })
      const token = (await page.getByRole('dialog').locator('code').innerText()).trim()
      const me = await context.request.get('/v1/users/me', { headers: { Authorization: `Bearer ${token}` } })
      expect(me.status()).toBe(200)
      expect((await me.json()).username).toBe(carol.username)
      await page.getByRole('dialog').getByRole('button', { name: '关闭' }).last().click()
    })

    await test.step('an SSH key', async () => {
      await page.getByRole('button', { name: '添加密钥' }).click()
      await page.getByRole('dialog').locator('textarea').fill(newKey('carol@laptop').public)
      await page.getByRole('dialog').getByRole('button', { name: '添加密钥' }).click()
      await page.getByText('carol@laptop').waitFor()
    })

    await test.step('the sessions, this one among them', async () => {
      await page.goto('/profile?tab=sessions')
      await page.getByText('当前设备').waitFor()
    })

    await test.step('signing in with TOTP', async () => {
      await signOut()
      await signIn()
      await page.getByLabel('验证器应用中的验证码').fill(totp(secret, 1))
      await page.getByRole('button', { name: '验证', exact: true }).click()
      await page.waitForURL(home)
    })

    await test.step('a wrong code is refused', async () => {
      await signOut()
      await signIn()
      await page.getByLabel('验证器应用中的验证码').fill('000000')
      await page.getByRole('button', { name: '验证', exact: true }).click()
      await page.getByText('验证码无效').waitFor()
    })

    await test.step('signing in with a recovery code', async () => {
      await page.getByRole('button', { name: '使用恢复码' }).click()
      await page.getByLabel('恢复码').fill(codes[0]!)
      await page.getByRole('button', { name: '验证', exact: true }).click()
      await page.waitForURL(home)
    })

    await test.step('an administrator resets the second factors', async () => {
      await admin.delete(`/v1/users/${carol.id}/mfa`, 204)
      await signOut()
      await signIn()
      await page.waitForURL(home)
    })
  },
)
