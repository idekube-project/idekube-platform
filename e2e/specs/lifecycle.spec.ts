import { administrator } from '../lib/accounts.ts'
import { expect, test, unique, until, type Json } from '../lib/fixtures'
import { kubectlWorkspaces, pod } from '../lib/kube'
import { coder } from '../lib/templates'

test('visibility actions belong to team templates', { tag: ['@templates'] }, async ({ admin, platform }) => {
  const template = await platform.template(coder(`Visibility ${unique()}`))
  const page = await platform.page(administrator.username, administrator.password)
  const path = `/templates/${template.id}`
  const menu = async () => {
    await page.goto(path)
    await page.getByRole('button', { name: 'More actions', exact: true }).click()
    await expect(page.getByRole('menuitem', { name: 'Disable', exact: true })).toBeVisible()
  }
  await menu()
  await expect(page.getByRole('menuitem', { name: 'Limit to the team' })).toBeVisible()
  await admin.post(`/v1${path}/move`, { team_id: null })
  await menu()
  await expect(page.getByRole('menuitem', { name: /Limit to the team|Share with everyone/ })).toHaveCount(0)
})

test('restore waits for release of the archived claim', { tag: ['@workspaces'] }, async ({ admin, platform }) => {
  const owner = await platform.user()
  const volume = await owner.client.post('/v1/volumes', { name: `release-${unique()}`, size_mb: 256 })
  platform.later(() => admin.delete(`/v1/volumes/${volume.id}`))
  const page = await platform.page(owner.username, owner.password)
  let phase = 'archiving'
  await page.route(/\/v1\/volumes\?/, async (route) => {
    const response = await route.fetch()
    const json = await response.json()
    const item = json.items.find((v: Json) => v.id === volume.id)
    if (item) Object.assign(item, { archive: 'archived', phase })
    await route.fulfill({ response, json })
  })
  await page.goto('/volumes')
  const row = page.getByRole('row', { name: new RegExp(volume.name) })
  await expect(row.getByText('Archiving', { exact: true })).toBeVisible()
  await expect(row.getByRole('button', { name: 'Restore' })).toHaveCount(0)
  phase = 'archived'
  await expect(row.getByRole('button', { name: 'Restore' })).toBeVisible()
})

test(
  'a deleting cluster waits for its final pod without querying node settings',
  { tag: ['@cluster'] },
  async ({ admin, platform }) => {
    const owner = await platform.user()
    const name = `cleanup-${unique()}`
    const template = await platform.template(coder(name))
    const made = await owner.client.post('/v1/clusters', {
      name,
      size: 2,
      template_id: template.id,
      worker_id: (await platform.local()).id,
    })
    const path = `/v1/clusters/${made.id}`
    platform.later(async () => {
      const r = await admin.raw('DELETE', path)
      expect([204, 404]).toContain(r.status())
      await until('cluster cleanup', async () => (await admin.raw('GET', path)).status() === 404)
    })
    await until('cluster running', async () => (await admin.get(path)).phase === 'running', 300)
    const held = pod(made.nodes[0].workspace_id)
    const marker = 'idekube.io/e2e-hold'
    const finalizers = () => JSON.parse(kubectlWorkspaces('get', 'pod', held, '-o', 'json')).metadata.finalizers ?? []
    const set = (values: string[]) =>
      kubectlWorkspaces(
        'patch',
        'pod',
        held,
        '--type=merge',
        '-p',
        JSON.stringify({ metadata: { finalizers: values } }),
      )
    set([...finalizers(), marker])
    try {
      await owner.client.delete(path, 204)
      await until(
        'pod termination',
        () => !!kubectlWorkspaces('get', 'pod', held, '-o', 'jsonpath={.metadata.deletionTimestamp}'),
      )
      await owner.client.delete(path, 204)
      expect((await owner.client.get(path)).phase).toBe('deleting')
      for (const resource of ['variables', 'network']) await owner.client.get(`${path}/${resource}`, 404)
      const page = await platform.page(owner.username, owner.password)
      const requests: string[] = []
      page.on('request', (request) => {
        if (request.url().includes(`${path}/`)) requests.push(new URL(request.url()).pathname)
      })
      await page.goto(`/clusters?c=${made.id}`)
      const drawer = page.getByRole('dialog', { name })
      await expect(drawer.getByText('Deleting')).toBeVisible()
      await expect(drawer.getByRole('button', { name: /^(Start|Stop|Edit|Delete)$/ })).toHaveCount(0)
      await page.goto(`/clusters/${made.id}/edit`)
      await expect(page.getByText('Deleting', { exact: true })).toBeVisible()
      await expect(page.getByRole('button', { name: 'Save', exact: true })).toHaveCount(0)
      expect(requests).toEqual([])
    } finally {
      set(finalizers().filter((f: string) => f !== marker))
    }
  },
)

test('a rolling upgrade shows inventory and ignores stale agent holds', { tag: ['@workers'] }, async ({ platform }) => {
  const local = await platform.local()
  const page = await platform.page(administrator.username, administrator.password)
  let connected = false
  const simulateOldAPI = (worker: Json) => {
    delete worker.capacity
    worker.inventory.cpu_m = 8500
    worker.agents.push({ ...worker.agents[0], instance: 'previous', connected, maintenance: 'stale maintenance' })
  }
  await page.route(/\/v1\/workers(\?.*)?$/, async (route) => {
    const response = await route.fetch()
    const workers = await response.json()
    simulateOldAPI(workers.find((worker: Json) => worker.id === local.id))
    await route.fulfill({ response, json: workers })
  })
  await page.route(`**/v1/workers/${local.id}`, async (route) => {
    const response = await route.fetch()
    const json = await response.json()
    simulateOldAPI(json)
    await route.fulfill({ response, json })
  })
  await page.goto('/workers')
  await expect(page.getByText(/8\.5 cores/)).toBeVisible()
  await page.goto(`/workers/${local.id}`)
  await expect(page.getByText(/8\.5 cores/)).toBeVisible()
  const resume = page.getByRole('button', { name: 'Resume as active' })
  await expect(resume).toHaveCount(0)
  connected = true
  await page.reload()
  await expect(resume).toBeVisible()
})
