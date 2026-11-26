// What the network specs share: workspaces on a chosen worker, how traffic
// between them ends, and rules added through the Network page.
import type { Page } from '@playwright/test'
import { until, type Json, type Platform, type User } from './fixtures'
import { kubectl, reach } from './kube'

// becomes waits until a curl from a workspace to address:port ends as want.
export const becomes = (what: string, from: string, address: string, port: number, want: string) =>
  until(
    what,
    () => {
      const got = reach(from, address, port)
      return got === want || got
    },
    90,
  )

// running creates a workspace on the local worker, in its creator's team, and
// waits for it to run.
export async function running(platform: Platform, who: User, template: Json, name: string, worker = 'local') {
  const team = (await who.client.get('/v1/users/me')).personal_team_id
  const where = await platform.worker(worker)
  const ws = await platform.workspace(who.client, {
    name,
    template_id: template.id,
    team_id: team,
    worker_id: where.id,
  })
  if (where.state === 'active') await platform.running(who.client, ws.id)
  return ws.id as string
}

// egressTarget returns an HTTP endpoint outside the workspaces namespace that
// every installation runs: the platform's own frontend pod.
export const egressTarget = () => ({
  ip: kubectl(
    'get',
    'pod',
    '-l',
    'app.kubernetes.io/component=frontend',
    '--field-selector=status.phase=Running',
    '-o',
    'jsonpath={.items[0].status.podIP}',
  ).trim(),
  port: 8080,
})

export async function rule(
  page: Page,
  r: { direction: string; action: string; peer: string; protocol?: string; ports?: string; note?: string },
) {
  await page.getByRole('button', { name: 'Add a rule' }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByRole('button', { name: r.direction, exact: true }).click()
  await dialog.getByRole('button', { name: r.action, exact: true }).click()
  if (r.direction === 'Reaching the workspace') {
    await dialog.getByRole('combobox').first().click()
    await page.getByRole('option', { name: r.peer }).click()
  } else {
    await dialog.getByLabel('Peer').fill(r.peer)
  }
  if (r.protocol) {
    await dialog.getByLabel('Protocol').click()
    await page.getByRole('option', { name: r.protocol, exact: true }).click()
  }
  await dialog.getByLabel('Ports').fill(r.ports ?? '')
  if (r.note) await dialog.getByLabel('Note').fill(r.note)
  await dialog.getByRole('button', { name: 'Keep' }).click()
}
