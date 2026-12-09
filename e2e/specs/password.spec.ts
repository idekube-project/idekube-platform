// A forgotten password, set anew with the link sent by email, Mailpit
// being the mail server.
import { baseURL } from '../lib/environment'
import { expect, test, unique, until } from '../lib/fixtures'
import { mailpit } from '../lib/services'

test(
  'a person who forgot their password sets another by email',
  { tag: ['@auth', '@extended', '@services'] },
  async ({ platform }) => {
    const mail = await mailpit(platform)
    const email = `pat-${unique()}@example.test`
    const pat = await platform.user('pat', { email })
    const page = platform.watch(await (await platform.context({ locale: 'en-US' })).newPage())

    await test.step('the sign-in page sends a link, saying nothing of whether the account exists', async () => {
      await page.goto('/login')
      await page.getByRole('link', { name: 'Forgot your password?' }).click()
      await page.getByLabel('Username or email address').fill(pat.username)
      await page.getByRole('button', { name: 'Send the link' }).click()
      await page.getByText('If an account matches, a link is on its way').waitFor()
    })

    let link = ''
    await test.step('the link arrives by email', async () => {
      let found: { ID: string } | undefined
      await until(
        'the email',
        async () => !!(found = (await mail.to(email)).find((m) => m.Subject.endsWith('Set a new password'))),
        90,
      )
      const text: string = (await mail.read(found!.ID)).Text
      link = text.match(/https?:\/\/\S+\/reset-password#\S+/)![0]
      expect(link.startsWith(`${baseURL()}/reset-password#`)).toBe(true)
    })

    await test.step('it sets a new password, which signs in', async () => {
      await page.goto(link)
      await page.getByLabel('New password', { exact: true }).fill('a-brand-new-password')
      await page.getByLabel('Confirm new password', { exact: true }).fill('a-brand-new-password')
      await page.getByRole('button', { name: 'Set the password' }).click()
      await page.waitForURL((url) => url.pathname === '/login')
      await page.getByLabel('Username').fill(pat.username)
      await page.getByLabel('Password').fill('a-brand-new-password')
      await page.getByRole('button', { name: 'Sign in' }).click()
      await page.waitForURL((url) => url.pathname === '/')
    })

    await test.step('the link works once', async () => {
      await page.context().clearCookies()
      await page.evaluate(() => {
        localStorage.clear()
        sessionStorage.clear()
      })
      await page.goto(link)
      await page.getByLabel('New password', { exact: true }).fill('yet-another-password')
      await page.getByLabel('Confirm new password', { exact: true }).fill('yet-another-password')
      await page.getByRole('button', { name: 'Set the password' }).click()
      await page.getByText('The link is no longer valid: ask for another.').waitFor()
    })
  },
)
