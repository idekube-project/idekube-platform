// The pictures of the user's guide (docs/docs/using), as a team's owner sees
// them: Lena leads vision-lab, which Max, Nia and Val belong to.
import { expect, shot } from '../lib/shots'

shot('using/img/workspaces.png', async ({ as, scene }) => {
  await scene.workspace('lena-lead', 'vision-lab', 'thesis')
  await scene.workspace('lena-lead', 'vision-lab', 'scratch', false)
  const page = await as('lena-lead', 'vision-lab')
  await expect(page.getByRole('row', { name: /thesis/ })).toContainText('Running')
  await expect(page.getByRole('row', { name: /scratch/ })).toContainText('Stopped')
  return page
})

shot('using/img/workspace-create.png', async ({ as, scene }) => {
  await scene.template()
  const page = await as('lena-lead', 'vision-lab')
  await page.goto('/workspaces/new')
  await expect(page.getByText('Python', { exact: true }).first()).toBeVisible()
  return page
})

shot('using/img/volumes.png', async ({ as, scene }) => {
  await scene.volume('lena-lead', 'vision-lab', 'datasets')
  const page = await as('lena-lead', 'vision-lab')
  await page.goto('/volumes')
  await expect(page.getByRole('row', { name: /datasets/ })).toBeVisible()
  return page
})

shot('using/img/templates.png', async ({ as, scene }) => {
  await scene.template()
  const page = await as('lena-lead', 'vision-lab')
  await page.goto('/templates')
  await expect(page.getByText('Python and VS Code in the browser.')).toBeVisible()
  return page
})

shot('using/img/profile.png', async ({ as }) => {
  const page = await as('lena-lead')
  await page.goto('/profile')
  await expect(page.getByLabel('Email')).toHaveValue('lena.lead@example.test')
  return page
})

shot('using/img/api-token.png', async ({ as }) => {
  const page = await as('lena-lead')
  await page.goto('/profile?tab=developer')
  await page.getByRole('button', { name: 'New token' }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByLabel('Name').fill('laptop CLI')
  await dialog.getByRole('combobox', { name: 'Access' }).click()
  await page.getByRole('option', { name: 'Custom scopes' }).click()
  await expect(dialog.getByText('Administrative permissions')).toBeVisible()
  return dialog
})
