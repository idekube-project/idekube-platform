// End-to-end OpenID Connect flows against a live Zitadel identity provider
// (`make minikube.zitadel`): first sign-in provisioning, repeat sign-in reuse,
// SSO session confirmation (prompt=login), local account linking and unlinking,
// auto_create=false refusal, and user_filter enforcement.
import type { Page } from '@playwright/test'
import { baseURL } from '../lib/environment'
import { expect, test, type Json } from '../lib/fixtures'
import { authenticateAtZitadel, createZitadelUser, loadZitadel, providerConfig } from '../lib/zitadel'

function upsertProvider(providers: Json[], entry: Record<string, unknown>): Record<string, unknown>[] {
  let replaced = false
  const next = providers.map((p: Json) => {
    if (p.name !== entry.name) return p
    replaced = true
    return entry
  })
  return replaced ? next : [...next, entry]
}

function providerMatches(existing: Json | undefined, desired: Record<string, unknown>): boolean {
  if (!existing) return false
  return (
    existing.display_name === desired.display_name &&
    existing.issuer === desired.issuer &&
    existing.allow_private_networks === desired.allow_private_networks &&
    existing.client_id === desired.client_id &&
    existing.auto_create === (desired.auto_create ?? true) &&
    JSON.stringify(existing.scopes ?? []) === JSON.stringify(desired.scopes ?? ['openid', 'profile', 'email']) &&
    JSON.stringify(existing.user_filter ?? {}) === JSON.stringify(desired.user_filter ?? {})
  )
}

async function configureProvider(
  platform: {
    admin: { get: (path: string) => Promise<Json> }
    settings: (s: string, p: Record<string, unknown>) => Promise<void>
  },
  entry: Record<string, unknown>,
) {
  const before = (await platform.admin.get('/v1/settings')).find((s: Json) => s.name === 'auth').value
    .providers as Json[]
  const existing = before.find((p: Json) => p.name === entry.name)
  if (providerMatches(existing, entry)) return
  await platform.settings('auth', {
    providers: upsertProvider(before, entry),
  })
}

test(
  'users sign in through Zitadel, reuse their account, and confirm via SSO',
  { tag: ['@auth', '@extended', '@zitadel'] },
  async ({ platform, admin }) => {
    const seed = loadZitadel()
    await configureProvider(platform, providerConfig(seed))
    const meta = await admin.get('/v1/meta')
    expect(meta.auth.providers).toContainEqual({ name: 'zitadel', display_name: 'Zitadel' })
    const upstream = await createZitadelUser(platform, seed, { prefix: 'zlogin', roles: ['idekube-member'] })

    const signIn = async (): Promise<Page> => {
      const page = platform.watch(await (await platform.context({ locale: 'en-US' })).newPage())
      await page.goto('/login')
      await page.getByRole('link', { name: 'Continue with Zitadel' }).click()
      await authenticateAtZitadel(page, seed, upstream)
      await page.waitForURL((url) => url.origin === baseURL() && url.pathname === '/')
      return page
    }

    const matchingUsers = async () =>
      (await admin.get(`/v1/users?q=${encodeURIComponent(upstream.username)}`)).items.filter(
        (u: Json) => u.username === upstream.username,
      )

    let provisioned: Json
    let sessionPage: Page

    await test.step('first sign-in provisions an OIDC account with Zitadel claims', async () => {
      sessionPage = await signIn()
      const found = await matchingUsers()
      expect(found).toHaveLength(1)
      provisioned = found[0]
      platform.later(() => admin.delete(`/v1/users/${provisioned.id}`))
      expect(provisioned.source).toBe('oidc:zitadel')
      expect(provisioned.email).toBe(upstream.email)
      expect(provisioned.display_name).toBe(upstream.display_name)

      await sessionPage.goto('/profile?tab=security')
      await sessionPage.getByText('This account signs in through zitadel, which keeps its password.').waitFor()
      const row = sessionPage.locator('li').filter({ hasText: 'Zitadel' })
      await expect(row.getByRole('button', { name: 'Unlink' })).toBeVisible()
    })

    await test.step('second sign-in in a fresh browser reuses the same account', async () => {
      await signIn()
      const found = await matchingUsers()
      expect(found).toHaveLength(1)
      expect(found[0].id).toBe(provisioned.id)
    })

    await test.step('SSO session confirmation prompts Zitadel re-authentication (prompt=login)', async () => {
      await sessionPage.goto('/profile?tab=developer')
      await sessionPage.getByRole('button', { name: 'New token' }).click()
      const tokenDialog = sessionPage.getByRole('dialog').first()
      await tokenDialog.getByLabel('Name').fill('zitadel-reauth')
      await tokenDialog.getByRole('button', { name: 'Create' }).click()

      const reauthDialog = sessionPage.getByRole('dialog', { name: 'Confirm it is you' })
      await expect(reauthDialog).toBeVisible()
      await expect(
        reauthDialog.getByText('You will sign in again at Zitadel and come back to this page; then do it once more.'),
      ).toBeVisible()

      const [authorizeReq] = await Promise.all([
        sessionPage.waitForRequest((req) => req.url().includes('/oauth/v2/authorize')),
        reauthDialog.getByRole('button', { name: 'Confirm' }).click(),
      ])
      const authorizeURL = new URL(authorizeReq.url())
      expect(authorizeURL.searchParams.get('prompt')).toBe('login')
      expect(authorizeURL.searchParams.get('max_age')).toBe('0')

      await authenticateAtZitadel(sessionPage, seed, upstream)
      await sessionPage.waitForURL((url) => url.origin === baseURL() && url.pathname === '/profile')

      // Now that the session is confirmed, creating the token succeeds without reauth.
      await sessionPage.goto('/profile?tab=developer')
      await sessionPage.getByRole('button', { name: 'New token' }).click()
      const confirmedDialog = sessionPage.getByRole('dialog').first()
      await confirmedDialog.getByLabel('Name').fill('zitadel-reauth')
      await confirmedDialog.getByRole('button', { name: 'Create' }).click()
      await expect(sessionPage.getByText('zitadel-reauth')).toBeVisible()
    })
  },
)

test(
  'a local user links and unlinks a Zitadel identity from their profile',
  { tag: ['@auth', '@extended', '@zitadel'] },
  async ({ platform, admin }) => {
    const seed = loadZitadel()
    await configureProvider(platform, providerConfig(seed))
    const local = await platform.user('zlink')
    const upstream = await createZitadelUser(platform, seed, { prefix: 'zlink-idp', roles: ['idekube-member'] })

    const page = await platform.page(local.username, local.password, { locale: 'en-US' })
    await page.goto('/profile?tab=security')

    await test.step('link the Zitadel identity after confirming password', async () => {
      const row = page.locator('li').filter({ hasText: 'Zitadel' })
      await row.getByRole('button', { name: 'Link' }).click()

      const reauth = page.getByRole('dialog', { name: 'Confirm it is you' })
      await expect(reauth).toBeVisible()
      await reauth.getByLabel('Password').fill(local.password)
      await reauth.getByRole('button', { name: 'Confirm' }).click()

      await authenticateAtZitadel(page, seed, upstream)
      await page.waitForURL((url) => url.origin === baseURL() && url.pathname === '/profile')
      await expect(page.getByText('zitadel is linked')).toBeVisible()
      await expect(
        page.locator('li').filter({ hasText: 'Zitadel' }).getByRole('button', { name: 'Unlink' }),
      ).toBeVisible()

      const identities = await local.client.get('/v1/users/me/identities')
      expect(identities).toHaveLength(1)
      expect(identities[0].provider).toBe('zitadel')
    })

    await test.step('signing in through Zitadel enters the linked local account', async () => {
      const ssoPage = platform.watch(await (await platform.context({ locale: 'en-US' })).newPage())
      await ssoPage.goto('/login')
      await ssoPage.getByRole('link', { name: 'Continue with Zitadel' }).click()
      await authenticateAtZitadel(ssoPage, seed, upstream)
      await ssoPage.waitForURL((url) => url.origin === baseURL() && url.pathname === '/')
      await ssoPage.goto('/profile?tab=account')
      await expect(ssoPage.getByRole('heading', { name: local.username })).toBeVisible()

      const created = (await admin.get(`/v1/users?q=${encodeURIComponent(upstream.username)}`)).items.filter(
        (u: Json) => u.username === upstream.username,
      )
      expect(created).toHaveLength(0)
    })

    await test.step('unlink the Zitadel identity from the profile', async () => {
      await page.goto('/profile?tab=security')
      const row = page.locator('li').filter({ hasText: 'Zitadel' })
      await row.getByRole('button', { name: 'Unlink' }).click()
      await page.getByRole('alertdialog').getByRole('button', { name: 'Unlink' }).click()
      await expect(page.getByText('Provider unlinked')).toBeVisible()
      await expect(row.getByRole('button', { name: 'Link' })).toBeVisible()
      expect(await local.client.get('/v1/users/me/identities')).toHaveLength(0)
    })
  },
)

test(
  'Zitadel enforces auto_create=false and user_filter rules',
  { tag: ['@auth', '@extended', '@zitadel'] },
  async ({ platform, admin }) => {
    const seed = loadZitadel()
    const outsider = await createZitadelUser(platform, seed, {
      prefix: 'zout',
      domain: 'outside.example.test',
      roles: [],
    })
    const allowed = await createZitadelUser(platform, seed, {
      prefix: 'zallow',
      domain: 'allowed.example.test',
      roles: ['idekube-member'],
    })

    await test.step('auto_create=false rejects an unlinked Zitadel account', async () => {
      await configureProvider(platform, providerConfig(seed, { auto_create: false }))
      const page = platform.watch(await (await platform.context({ locale: 'en-US' })).newPage())
      await page.goto('/login')
      await page.getByRole('link', { name: 'Continue with Zitadel' }).click()
      await authenticateAtZitadel(page, seed, outsider)
      await page.waitForURL((url) => url.origin === baseURL() && url.pathname === '/login')
      expect(new URL(page.url()).searchParams.get('error')).toBe('oidc_no_account')
      await expect(page.getByRole('alert')).toContainText('No account is linked to this sign-in.')

      const found = (await admin.get(`/v1/users?q=${encodeURIComponent(outsider.username)}`)).items.filter(
        (u: Json) => u.username === outsider.username,
      )
      expect(found).toHaveLength(0)
    })

    await test.step('user_filter rejects non-matching accounts and admits matching ones', async () => {
      await configureProvider(
        platform,
        providerConfig(seed, {
          auto_create: true,
          user_filter: {
            email: { $regex: '@allowed\\.example\\.test$' },
            'urn:zitadel:iam:org:project:roles.idekube-member': { $exists: true },
          },
        }),
      )

      const rejectedPage = platform.watch(await (await platform.context({ locale: 'en-US' })).newPage())
      await rejectedPage.goto('/login')
      await rejectedPage.getByRole('link', { name: 'Continue with Zitadel' }).click()
      await authenticateAtZitadel(rejectedPage, seed, outsider)
      await rejectedPage.waitForURL((url) => url.origin === baseURL() && url.pathname === '/login')
      expect(new URL(rejectedPage.url()).searchParams.get('error')).toBe('oidc_filtered')
      await expect(rejectedPage.getByRole('alert')).toContainText('Your account is not allowed to use this platform.')

      const foundOutsider = (await admin.get(`/v1/users?q=${encodeURIComponent(outsider.username)}`)).items.filter(
        (u: Json) => u.username === outsider.username,
      )
      expect(foundOutsider).toHaveLength(0)

      const admittedPage = platform.watch(await (await platform.context({ locale: 'en-US' })).newPage())
      await admittedPage.goto('/login')
      await admittedPage.getByRole('link', { name: 'Continue with Zitadel' }).click()
      await authenticateAtZitadel(admittedPage, seed, allowed)
      await admittedPage.waitForURL((url) => url.origin === baseURL() && url.pathname === '/')

      const foundAllowed = (await admin.get(`/v1/users?q=${encodeURIComponent(allowed.username)}`)).items.filter(
        (u: Json) => u.username === allowed.username,
      )
      expect(foundAllowed).toHaveLength(1)
      platform.later(() => admin.delete(`/v1/users/${foundAllowed[0].id}`))
      expect(foundAllowed[0].source).toBe('oidc:zitadel')
    })
  },
)
