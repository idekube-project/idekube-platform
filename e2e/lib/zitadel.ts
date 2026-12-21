// Helpers for the development Zitadel OIDC provider (`make minikube.zitadel`):
// loading seeded credentials, creating disposable Zitadel accounts for isolated
// specs, and driving Zitadel's login pages in Playwright.
import { readFileSync } from 'node:fs'
import { request, type Page } from '@playwright/test'
import { unique, type Platform } from './fixtures'

export type ZitadelUser = {
  id: string
  username: string
  password: string
  email: string
  display_name: string
  roles: string[]
}

export type ZitadelSeed = {
  issuer: string
  org_id: string
  project_id: string
  app_id: string
  client_id: string
  client_secret: string
  pat: string
  users: {
    member: ZitadelUser
    linker: ZitadelUser
    outsider: ZitadelUser
  }
}

export function loadZitadel(): ZitadelSeed {
  const path = process.env.ZITADEL_SEED ?? 'zitadel.json'
  return JSON.parse(readFileSync(path, 'utf8')) as ZitadelSeed
}

// createUser provisions a disposable human account in Zitadel (verified email,
// non-expiring password) and deletes it when the test ends.
export async function createZitadelUser(
  platform: Platform,
  seed: ZitadelSeed,
  options: { prefix?: string; domain?: string; roles?: string[] } = {},
): Promise<ZitadelUser> {
  const id = unique()
  const prefix = options.prefix ?? 'zuser'
  const domain = options.domain ?? 'allowed.example.test'
  const username = `${prefix}-${id}`
  const password = `Zitadel-${id}A!`
  const email = `${username}@${domain}`
  const displayName = `Zitadel ${prefix} ${id}`
  const roles = options.roles ?? []

  const api = await request.newContext({
    baseURL: seed.issuer,
    extraHTTPHeaders: {
      Authorization: `Bearer ${seed.pat}`,
      'Content-Type': 'application/json',
      Accept: 'application/json',
    },
  })
  platform.later(() => api.dispose())

  const created = await api.post('/v2/users/human', {
    data: {
      username,
      organization: { orgId: seed.org_id },
      profile: {
        givenName: 'Zitadel',
        familyName: `${prefix}-${id}`,
        displayName,
        preferredLanguage: 'en',
      },
      email: { email, isVerified: true },
      password: { password, changeRequired: false },
    },
  })
  if (!created.ok()) throw new Error(`zitadel create user: ${created.status()} ${await created.text()}`)
  const userID = ((await created.json()) as { userId: string }).userId

  platform.later(async () => {
    const cleanup = await request.newContext({
      baseURL: seed.issuer,
      extraHTTPHeaders: { Authorization: `Bearer ${seed.pat}` },
    })
    try {
      await cleanup.delete(`/v2/users/${userID}`)
    } finally {
      await cleanup.dispose()
    }
  })

  if (roles.length) {
    const grant = await api.post(`/management/v1/users/${userID}/grants`, {
      data: { projectId: seed.project_id, roleKeys: roles },
    })
    if (!grant.ok()) throw new Error(`zitadel grant roles: ${grant.status()} ${await grant.text()}`)
  }

  return { id: userID, username, password, email, display_name: displayName, roles }
}

// providerConfig builds an auth.providers entry for the seeded Zitadel OIDC app.
export function providerConfig(seed: ZitadelSeed, overrides: Record<string, unknown> = {}): Record<string, unknown> {
  return {
    name: 'zitadel',
    display_name: 'Zitadel',
    issuer: seed.issuer,
    allow_private_networks: true,
    client_id: seed.client_id,
    client_secret: seed.client_secret,
    scopes: ['openid', 'profile', 'email'],
    auto_create: true,
    ...overrides,
  }
}

// authenticateAtZitadel completes Zitadel's hosted login pages (both initial
// sign-in and prompt=login re-authentication) until Zitadel redirects away.
export async function authenticateAtZitadel(
  page: Page,
  seed: ZitadelSeed,
  user: Pick<ZitadelUser, 'username' | 'password'>,
) {
  const zitadelHost = new URL(seed.issuer).host
  await page.waitForURL((url) => url.host === zitadelHost)

  // Zitadel may present a login-name form, an account chooser (when a session
  // already exists), or jump straight to the password screen (on prompt=login).
  const loginName = page.locator('input#loginName, input[name="loginName"]').first()
  const passwordInput = page.locator('input#password, input[name="password"]').first()
  const useOther = page.locator('button[name="add"], a[href*="loginname"]').first()
  const skip = page.locator('button#skip-button, button[name="skip"]').first()

  const deadline = Date.now() + 60_000
  while (Date.now() < deadline) {
    if (URL.canParse(page.url()) && new URL(page.url()).host !== zitadelHost) return

    if (await passwordInput.isVisible()) {
      await passwordInput.fill(user.password)
      await page.locator('button#submit-button, button[type="submit"]').first().click()
      await page.waitForLoadState('domcontentloaded')
      continue
    }

    if (await loginName.isVisible()) {
      await loginName.fill(user.username)
      await page.locator('button#submit-button, button[type="submit"]').first().click()
      await page.waitForLoadState('domcontentloaded')
      continue
    }

    if (await skip.isVisible()) {
      await skip.click()
      await page.waitForLoadState('domcontentloaded')
      continue
    }

    if (await useOther.isVisible()) {
      await useOther.click()
      await page.waitForLoadState('domcontentloaded')
      continue
    }

    await page.waitForTimeout(250)
  }

  throw new Error(`stuck on Zitadel login page: ${page.url()}`)
}
