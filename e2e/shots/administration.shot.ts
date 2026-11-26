// The pictures of the administrator's guide (docs/docs/administration), as
// Ada, who holds super_admin, sees them.
import { expect, shot } from '../lib/shots'

shot('administration/img/users.png', async ({ as }) => {
  const page = await as('ada-admin')
  await page.goto('/users')
  await expect(page.getByRole('row', { name: /lena-lead/ })).toBeVisible()
  return page
})

shot('administration/img/team-members.png', async ({ as, scene }) => {
  const team = await scene.team('vision-lab')
  const page = await as('lena-lead', 'vision-lab')
  await page.goto(`/teams/${team.id}`)
  await page.getByRole('tab', { name: 'Members' }).click()
  await expect(page.getByRole('row', { name: /val-viewer/ })).toBeVisible()
  return page
})

shot('administration/img/workers.png', async ({ as }) => {
  const page = await as('ada-admin')
  await page.goto('/workers')
  await expect(page.getByRole('row', { name: /local/ })).toContainText('Online')
  return page
})

shot('administration/img/settings.png', async ({ as }) => {
  const page = await as('ada-admin')
  await page.goto('/settings?section=workspaces')
  await expect(page.getByRole('main').getByText('Workspaces', { exact: true }).nth(1)).toBeVisible()
  return page
})

shot('administration/img/plugins.png', async ({ as }) => {
  const page = await as('ada-admin')
  await page.goto('/plugins')
  await expect(page.getByText('Canvas').first()).toBeVisible()
  return page
})
