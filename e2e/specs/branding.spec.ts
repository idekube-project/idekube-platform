// The Branding plugin: an administrator dresses the platform, which every
// visitor then sees, the sign-in page first; turned off, it looks as before.
import { administrator } from '../lib/accounts.ts'
import { expect, test, until } from '../lib/fixtures'

// An 8×8 PNG, opaque red.
const PNG = Buffer.from(
  'iVBORw0KGgoAAAANSUhEUgAAAAgAAAAIAQMAAAD+wSzIAAAABlBMVEX/AAD///9BHTQRAAAAC0lEQVQI12NgwAUAABgAAeD2O6QAAAAASUVORK5CYII=',
  'base64',
)

test(
  'an installation dresses the platform in its own brand',
  { tag: ['@plugins', '@extended'] },
  async ({ platform }) => {
    await platform.plugin('branding', true)
    await platform.settings('branding', { primary: '', primary_dark: '' })
    await platform.settings('platform', { cdn_url: '' })
    platform.later(async () => {
      // On again for a moment, the last step having turned it off: every
      // replica hears of it within moments.
      await platform.admin.put('/v1/plugins/branding', { enabled: true })
      for (const name of ['logo', 'login_background', 'background'])
        await until(
          `the ${name} removed`,
          async () =>
            (await platform.admin.api.delete(`/v1/branding/images/${name}`, { headers: platform.admin.headers })).ok(),
          30,
        )
    })
    const admin = await platform.page(administrator.username, administrator.password, { locale: 'en-US' })

    await test.step('the administrator sets a colour and uploads images', async () => {
      await admin.goto('/branding')
      const identity = admin.locator('form', { has: admin.getByRole('heading', { name: 'Name and colours' }) })
      await identity.getByRole('textbox', { name: 'Colour', exact: true }).fill('#aa3300')
      await identity.getByRole('button', { name: 'Save changes' }).click()
      await admin.getByText('Saved.').waitFor()
      for (const [name, label] of [
        ['logo.png', 'Logo'],
        ['backdrop.png', 'Sign-in backdrop'],
        ['pages.png', 'Backdrop'],
      ] as const) {
        await admin.getByLabel(label, { exact: true }).setInputFiles({ name, mimeType: 'image/png', buffer: PNG })
        const dialog = admin.getByRole('dialog')
        await dialog.waitFor()
        await dialog.getByRole('button', { name: 'Save changes' }).click()
        await dialog.waitFor({ state: 'hidden' })
        await admin.getByText('Image saved.').last().waitFor()
      }
      await expect(
        admin.getByRole('link', { name: 'IDEKube' }).locator('img[src^="/v1/branding/images/logo?v="]'),
      ).toBeVisible()
      // Behind every page, under a veil of the theme's background.
      await expect
        .poll(() => admin.locator('main > [aria-hidden="true"]').evaluate((el) => getComputedStyle(el).backgroundImage))
        .toContain('/v1/branding/images/background?v=')
    })

    await test.step('the administrator configures a platform CDN origin and resets it', async () => {
      await admin.route('https://cdn.example.com/**', (route) =>
        route.fulfill({
          status: 200,
          contentType: 'image/png',
          headers: {
            'access-control-allow-origin': '*',
            'cross-origin-resource-policy': 'cross-origin',
          },
          body: PNG,
        }),
      )
      await admin.getByRole('link', { name: 'Platform settings' }).click()
      await expect(admin).toHaveURL(/\/settings\?section=platform/)
      const cdnInput = admin.getByLabel('CDN origin URL', { exact: true })
      await cdnInput.fill('https://cdn.example.com/')
      await admin.getByRole('button', { name: 'Save changes' }).click()
      await until(
        'platform cdn_url normalized and applied to branding meta',
        async () => {
          const meta = await platform.admin.get('/v1/meta')
          return (
            typeof meta.branding?.logo === 'string' &&
            meta.branding.logo.startsWith('https://cdn.example.com/v1/branding/images/logo?v=')
          )
        },
        30,
      )
      await expect(
        admin
          .getByRole('link', { name: 'IDEKube' })
          .locator('img[src^="https://cdn.example.com/v1/branding/images/logo?v="]'),
      ).toBeVisible()
      const cdnField = admin.locator('[data-slot="field"]', { has: cdnInput })
      await cdnField.getByRole('button', { name: 'Reset' }).click()
      await admin.getByRole('alertdialog').getByRole('button', { name: 'Reset' }).click()
      await until(
        'platform cdn_url reset to platform origin',
        async () => {
          const meta = await platform.admin.get('/v1/meta')
          return typeof meta.branding?.logo === 'string' && meta.branding.logo.startsWith('/v1/branding/images/logo?v=')
        },
        30,
      )
      await admin.unroute('https://cdn.example.com/**')
    })

    await test.step('a visitor sees it before signing in, and again at once next time', async () => {
      const page = platform.watch(await (await platform.context()).newPage())
      await page.goto('/login')
      const primary = () => page.evaluate(() => document.documentElement.style.getPropertyValue('--primary'))
      await expect.poll(primary).toBe('#aa3300')
      await expect(page.locator('main img[src^="/v1/branding/images/logo?v="]')).toBeVisible()
      expect(await page.evaluate(() => document.documentElement.style.getPropertyValue('--login-backdrop'))).toContain(
        '/v1/branding/images/login_background?v=',
      )
      // Before the platform says anything, from what the browser kept.
      await page.route('**/v1/meta', (route) => new Promise(() => void route))
      await page.reload({ waitUntil: 'domcontentloaded' })
      expect(await primary()).toBe('#aa3300')
      await page.unroute('**/v1/meta')
    })

    await test.step('turned off, the platform looks as it always did', async () => {
      await platform.admin.put('/v1/plugins/branding', { enabled: false })
      await admin.reload()
      await expect(admin.getByRole('link', { name: 'IDEKube' }).locator('img')).toHaveCount(0)
      expect(await admin.evaluate(() => document.documentElement.style.getPropertyValue('--primary'))).toBe('')
      expect(await admin.evaluate(() => localStorage.getItem('idekube.paint'))).toBeNull()
    })
  },
)
