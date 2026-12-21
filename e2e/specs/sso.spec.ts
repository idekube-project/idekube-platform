// Signing in through an identity provider, the development Gitea acting as
// one over OpenID Connect: a first sign-in makes an account of its own,
// apart from a local account of the same name, and later ones reuse it.
import { chromium, type Page } from '@playwright/test'
import { baseURL } from '../lib/environment'
import { expect, test, unique, type Json } from '../lib/fixtures'
import { forge as development } from '../lib/services'

test(
  'people sign in through an identity provider, apart from local accounts',
  { tag: ['@auth', '@extended', '@services'] },
  async ({ platform, admin }) => {
    const provider = 'forge'
    const forge = await development(platform, 'gitea', `${baseURL()}/v1/auth/oidc/${provider}/callback`)
    const before = (await admin.get('/v1/settings')).find((s: Json) => s.name === 'auth').value.providers
    await platform.settings('auth', {
      providers: [
        ...before.filter((p: Json) => p.name !== provider),
        {
          name: provider,
          display_name: 'Gitea',
          client_id: forge.clientID,
          client_secret: forge.clientSecret,
          issuer: forge.url,
          allow_private_networks: true,
        },
      ],
    })
    // A local account already holds the name the provider gives.
    const local = await admin.post('/v1/users', { username: forge.username, password: `local-${unique()}` }, 201)
    platform.later(() => admin.delete(`/v1/users/${local.id}`))
    const mine = async () =>
      (await admin.get(`/v1/users?q=${encodeURIComponent(forge.username)}`)).items.filter((u: Json) =>
        u.username.startsWith(forge.username),
      )

    // The forge is plain HTTP, which Chrome's HTTPS-First mode would stop at an interstitial.
    const browser = await chromium.launch({
      channel: 'chrome',
      args: [
        '--disable-features=HttpsFirstBalancedModeAutoEnable,HttpsUpgrades,HttpsFirstModeV2ForTypicallySecureUsers',
      ],
    })
    platform.later(() => browser.close())
    const signIn = async (first: boolean): Promise<Page> => {
      const page = await (await browser.newContext({ baseURL: baseURL(), locale: 'en-US' })).newPage()
      page.on('pageerror', (e) => platform.problems.push(`pageerror: ${e.message}`))
      await page.goto('/login')
      await page.getByRole('link', { name: 'Continue with Gitea' }).click()
      await page.waitForURL((url) => url.host === forge.host)
      await page.locator('input[name=user_name]').fill(forge.username)
      await page.locator('input[name=password]').fill(forge.password)
      await page
        .locator('form')
        .getByRole('button', { name: /Sign In/i })
        .click()
      if (first) await page.getByRole('button', { name: /Authorize Application/i }).click()
      await page.waitForURL((url) => url.origin === baseURL() && url.pathname === '/')
      return page
    }

    let made: Json
    await test.step('a first sign-in makes an account of its own, named after its provider', async () => {
      const page = await signIn(true)
      const accounts = await mine()
      expect(accounts).toHaveLength(2)
      made = accounts.find((u: Json) => u.username === `${forge.username}@${provider}`)
      expect(made?.source).toBe(`oidc:${provider}`)
      platform.later(() => admin.delete(`/v1/users/${made.id}`))
      expect(accounts.find((u: Json) => u.username === forge.username).source).toBe('local')
      await page.goto('/profile?tab=security')
      await page.getByText('This account signs in through forge, which keeps its password.').waitFor()
    })

    await test.step('a later sign-in reuses it', async () => {
      await signIn(false)
      const accounts = await mine()
      expect(accounts).toHaveLength(2)
      expect(accounts.map((u: Json) => u.id)).toContain(made.id)
    })
  },
)
