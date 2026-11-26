// The Analysis plugin: sign-ins are counted at once, and the day's counts
// are downloaded, people named by pseudonyms.
import { readFileSync } from 'node:fs'
import { administrator } from '../lib/accounts.ts'
import { expect, test, until } from '../lib/fixtures'

test(
  'those who study the platform see and export how it is used',
  { tag: ['@plugins', '@extended'] },
  async ({ platform }) => {
    await platform.plugin('analysis', true)
    const ida = await platform.user('ida')
    const page = await platform.page(ida.username, ida.password, { locale: 'en-US' })
    await page.waitForURL((url) => !url.pathname.startsWith('/login'))
    const today = new Date().toISOString().slice(0, 10)
    await until(
      'the sign-in counted',
      async () => (await platform.admin.get(`/v1/analysis/summary?since=${today}&until=${today}`)).days[0].logins > 0,
      60,
    )

    const admin = await platform.page(administrator.username, administrator.password, { locale: 'en-US' })
    await admin.goto('/analysis')
    await admin.getByText('Active people').first().waitFor()
    await admin.getByRole('img', { name: 'Active people' }).waitFor()
    const download = admin.waitForEvent('download')
    await admin.getByRole('button', { name: 'Download CSV' }).click()
    const csv = readFileSync(await (await download).path(), 'utf8')
    expect(csv.split('\n')[0]).toBe('day,person,logins,starts,workspaces,running_minutes,active_minutes')
    expect(csv).toContain(`${today},`)
    expect(csv).not.toContain(ida.username)
  },
)
