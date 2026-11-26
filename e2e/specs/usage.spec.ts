// What workspaces and nodes use: the local worker's agent samples its
// kubelet every minute, and administrators and the workspace's people see it.
import { administrator } from '../lib/accounts.ts'
import { expect, test, unique, until } from '../lib/fixtures'
import { coder } from '../lib/templates'

test('what a workspace uses is told, to its person and to administrators', { tag: ['@ops'] }, async ({ platform }) => {
  const una = await platform.user('una')
  const template = await platform.template(coder(`Usage ${unique()}`))
  const ws = await platform.workspace(una.client, { name: 'busy', template_id: template.id })
  await platform.running(una.client, ws.id)

  await test.step('the agent tells what it uses within a minute or two', async () => {
    await until('measured', async () => (await una.client.get(`/v1/workspaces/${ws.id}/usage`)).measured === true, 180)
    const used = await una.client.get(`/v1/workspaces/${ws.id}/usage`)
    expect(used.memory_mb).toBeGreaterThan(0)
  })

  await test.step('its drawer shows it', async () => {
    const page = await platform.page(una.username, una.password, { locale: 'en-US' })
    await page.goto(`/?ws=${ws.id}`)
    await page.getByRole('dialog').getByText('Using now').waitFor()
  })

  await test.step('administrators see the nodes and the workspace among the busiest', async () => {
    const admin = await platform.page(administrator.username, administrator.password, { locale: 'en-US' })
    await admin.goto('/usage')
    await admin.getByRole('heading', { name: 'Nodes' }).waitFor()
    await admin.getByRole('meter', { name: 'CPU' }).first().waitFor()
    await admin.getByRole('button', { name: 'Memory' }).last().click()
    await admin.getByRole('link', { name: 'busy' }).waitFor()
  })
})
