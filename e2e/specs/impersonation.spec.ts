// A browser keeps several accounts signed in and switches among them; an
// administrator acts as someone, recorded as both, and comes back.
import { administrator } from '../lib/accounts.ts'
import { expect, test, until, type Json } from '../lib/fixtures'

test(
  'an administrator acts as someone and comes back to their own account',
  { tag: ['@auth', '@extended'] },
  async ({ platform, admin }) => {
    const sam = await platform.user('sam')
    const page = await platform.page(administrator.username, administrator.password)
    const me = page.getByRole('button', { name: new RegExp(`@${administrator.username}`) })

    await test.step('acting as someone asks first, and who asks', async () => {
      await page.goto(`/users?q=${sam.username}`)
      await page
        .getByRole('row')
        .filter({ hasText: sam.username })
        .getByRole('button', { name: 'Act as this account' })
        .click()
      await page.getByRole('alertdialog').getByRole('button', { name: 'Act as this account' }).click()
      const reauth = page.getByRole('dialog', { name: 'Confirm it is you' })
      await reauth.getByLabel('Password').fill(administrator.password)
      await reauth.getByRole('button', { name: 'Confirm' }).click()
      await expect(page.getByRole('status').filter({ hasText: `are acting as ${sam.username}` })).toBeVisible()
    })

    await test.step('what they do is recorded as done for them', async () => {
      await page.goto('/volumes/new')
      await page.getByLabel('Name', { exact: true }).fill('as-sam')
      await page.getByRole('button', { name: 'Create volume' }).click()
      await until('volume created as sam', async () => {
        const listed = await sam.client.get('/v1/volumes?q=as-sam')
        const made = listed.items.find((v: Json) => v.name === 'as-sam')
        if (!made) return false
        platform.later(() => admin.delete(`/v1/volumes/${made.id}`))
        return true
      })
      const records = await admin.get(`/v1/audit?action=volume.create&q=${sam.username}`)
      expect(records.items[0].actor_name).toBe(sam.username)
      expect(records.items[0].impersonator_name).toBe(administrator.username)
    })

    await test.step('stopping comes back to the administrator', async () => {
      await page.getByRole('button', { name: 'Stop acting as them' }).click()
      await expect(me).toBeVisible()
      await expect(page.getByRole('status').filter({ hasText: 'are acting as' })).toBeHidden()
    })

    await test.step('another account signs in beside, and the browser switches back', async () => {
      await me.click()
      await page.getByRole('menuitem', { name: 'Sign in to another account' }).click()
      await expect(page.getByRole('button', { name: new RegExp(`@${administrator.username}`) })).toBeVisible()
      await page.getByLabel('Username').fill(sam.username)
      await page.getByLabel('Password').fill(sam.password)
      await page.keyboard.press('Enter')
      const samMenu = page.getByRole('button', { name: new RegExp(`@${sam.username}`) })
      await samMenu.click()
      await page.getByRole('menuitem', { name: new RegExp(`@${administrator.username}`) }).click()
      await expect(me).toBeVisible()
    })
  },
)
