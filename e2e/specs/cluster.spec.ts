// Clusters: workspaces run as the nodes of one, all at once or none, that
// reach each other by name and over ssh, from the Clusters page, in Chinese.
import { spawnSync } from 'node:child_process'
import { context, workspacesNamespace } from '../lib/environment'
import { expect, test, unique, until, type Client, type Json } from '../lib/fixtures'
import { inWorkspace, kubectl, kubectlWorkspaces } from '../lib/kube'
import { coder } from '../lib/templates'

const cluster = (client: Client, id: string): Promise<Json> => client.get(`/v1/clusters/${id}`)
const sh = (workspace: string, command: string) => inWorkspace(workspace, 'sh', '-c', command)
// Deletes a cluster unless the test did, and waits for its nodes to go.
const forget = (admin: Client, id: string, nodes: string) => async () => {
  const there = await admin.api.get(`/v1/clusters/${id}`, { headers: admin.headers })
  if (there.ok()) await admin.delete(`/v1/clusters/${id}`)
  await until('its nodes gone', async () => (await admin.get(`/v1/workspaces?all=true&q=${nodes}`)).total === 0)
}

test('the nodes of a cluster run together and reach each other', { tag: ['@cluster'] }, async ({ platform, admin }) => {
  await platform.sharedVolumes()
  const kim = await platform.user('kim')
  const name = `Cluster ${unique()}`
  await platform.template(coder(name))
  const data = await kim.client.post('/v1/volumes', { name: 'data', size_mb: 256, class: 'shared' })
  platform.later(() => admin.delete(`/v1/volumes/${data.id}`))
  const page = await platform.page(kim.username, kim.password, { locale: 'zh-CN' })

  let id = ''
  await test.step('a person creates one of three nodes with a shared volume', async () => {
    await page.goto('/clusters/new')
    await page.getByRole('radio', { name: new RegExp(name) }).click()
    await page.getByLabel('名称', { exact: true }).fill('mpi')
    await page.getByLabel('节点数').fill('3')
    await page.getByRole('button', { name: '挂载存储卷' }).click()
    await page.getByRole('combobox', { name: '存储卷' }).click()
    await page.getByRole('option', { name: 'data · 共享' }).click()
    await platform.onLocal(page)
    await page.getByRole('button', { name: '创建集群' }).click()
    await page.waitForURL((url) => url.pathname === '/clusters' && !!url.searchParams.get('c'))
    id = (await kim.client.get('/v1/clusters')).items[0].id
    expect(new URL(page.url()).searchParams.get('c')).toBe(id)
    platform.later(forget(admin, id, 'mpi-node'))
    await until('every node runs', async () => (await cluster(kim.client, id)).phase === 'running', 300)
    const drawer = page.getByRole('dialog', { name: 'mpi' })
    await drawer.getByText('运行中').first().waitFor()
    await drawer.getByRole('button', { name: '关闭' }).click()
    await page.getByRole('row', { name: /mpi/ }).getByText('运行中').waitFor()
  })

  const nodes: string[] = (await cluster(kim.client, id)).nodes.map((n: Json) => n.workspace_id)
  await test.step('each node knows the others, and reaches them by name and over ssh', async () => {
    // The size, which changes, reaches the user's shells, not the container's own processes.
    expect(sh(nodes[1]!, "su idekube -lc 'echo $IDEKUBE_CLUSTER_RANK/$IDEKUBE_CLUSTER_SIZE'").stdout.trim()).toBe('1/3')
    for (const node of nodes) {
      expect(sh(nodes[0]!, `getent hosts ws-${node}-0.ws-${node}`).status).toBe(0)
    }
    // As the workspace's user, whose the client's configuration is.
    const reached = sh(nodes[0]!, "su idekube -c 'ssh -o BatchMode=yes node-2 hostname'")
    expect(reached.stdout.trim(), reached.stderr).toBe(`ws-${nodes[2]}-0`)
  })

  await test.step('what one node writes to the shared volume, another reads', async () => {
    expect(sh(nodes[0]!, 'echo together > /data/hello').status).toBe(0)
    expect(sh(nodes[2]!, 'cat /data/hello').stdout).toBe('together\n')
  })

  await test.step('a node is marked, and offers nothing that would set it apart', async () => {
    await page.goto('/')
    const row = page.getByRole('row', { name: /mpi-node-1/ })
    await row.getByText('mpi · node-1').waitFor()
    await expect(row.getByRole('checkbox')).toBeDisabled()
    await row.getByText('mpi · node-1').click()
    const drawer = page.getByRole('dialog')
    await drawer.getByText('该工作空间属于 mpi，请在那里启动、停止、修改或删除。').waitFor()
    await expect(drawer.getByRole('button', { name: '停止', exact: true })).toBeDisabled()
    await expect(drawer.getByRole('link', { name: '编辑挂载' })).toHaveCount(0)
    await expect(drawer.getByRole('button', { name: '添加变量' })).toHaveCount(0)
    const refused = await kim.client.post(`/v1/workspaces/${nodes[1]}/stop`, undefined, 409)
    expect(refused.code).toBe('workspace_managed')
  })

  const pods = () =>
    Object.fromEntries(
      nodes.map((node) => [node, kubectlWorkspaces('get', 'pod', `ws-${node}-0`, '-o', 'jsonpath={.metadata.uid}')]),
    )
  await test.step('it grows and shrinks while it runs, the other nodes left running as they are', async () => {
    const before = pods()
    await page.goto(`/clusters/${id}/edit`)
    await page.getByLabel('节点数').fill('4')
    await page.getByText('新增 1 个与 node-0 相同的节点，其余节点照常运行，不会重启。').waitFor()
    await page.getByRole('button', { name: '保存' }).click()
    await page.waitForURL((url) => url.pathname === '/clusters')
    await until('the new node runs', async () => (await cluster(kim.client, id)).phase === 'running', 300)
    const grown: string[] = (await cluster(kim.client, id)).nodes.map((n: Json) => n.workspace_id)
    expect(grown).toHaveLength(4)
    await until('told of it', () => sh(nodes[0]!, 'wc -l < /run/idekube/ssh/hosts').stdout.trim() === '4')
    expect(sh(nodes[0]!, "su idekube -lc 'echo $IDEKUBE_CLUSTER_SIZE'").stdout.trim()).toBe('4')
    const reached = sh(nodes[0]!, "su idekube -c 'ssh -o BatchMode=yes node-3 cat /data/hello'")
    expect(reached.stdout, reached.stderr).toBe('together\n')
    expect(pods()).toEqual(before)

    await page.goto(`/clusters/${id}/edit`)
    await page.getByLabel('节点数').fill('3')
    await page.getByRole('button', { name: '保存' }).click()
    await page
      .getByRole('alertdialog')
      .getByText(/mpi-node-3/)
      .waitFor()
    await page.getByRole('alertdialog').getByRole('button', { name: '删除' }).click()
    await page.waitForURL((url) => url.pathname === '/clusters')
    await until('it is gone', async () => (await kim.client.get(`/v1/workspaces?q=mpi-node-3`)).total === 0, 180)
    expect((await cluster(kim.client, id)).phase).toBe('running')
    expect(pods()).toEqual(before)
  })

  await test.step('its row opens it, and it is changed whole from its form', async () => {
    await page.goto('/clusters')
    // Anywhere on the row, not its name alone.
    await page.getByRole('row', { name: /mpi/ }).getByText('运行中').click()
    const drawer = page.getByRole('dialog')
    await drawer.getByText('data', { exact: true }).waitFor()
    await drawer.getByText('同时设置在每个节点上，之后新增的节点也会有。之后打开的终端和 SSH 会话可以读到。').waitFor()
    await drawer.getByRole('button', { name: '编辑' }).click()
    await page.waitForURL((url) => url.pathname === `/clusters/${id}/edit`)
    await expect(page.getByLabel('名称', { exact: true })).toHaveValue('mpi')
    await page.getByLabel('空闲多久后停止').fill('45')
    await page.getByRole('button', { name: '保存' }).click()
    await page.waitForURL((url) => url.pathname === '/clusters' && url.searchParams.get('c') === id)
    expect((await cluster(kim.client, id)).idle_timeout_s).toBe(2700)
    expect((await cluster(kim.client, id)).phase).toBe('running')
  })

  await test.step('stopping the cluster stops every node', async () => {
    await page.getByRole('dialog').getByRole('button', { name: '停止' }).click()
    await until('every node stopped', async () => (await cluster(kim.client, id)).phase === 'stopped', 180)
  })

  await test.step('deleting it removes its nodes and what they were reached by', async () => {
    await page.getByRole('dialog').getByRole('button', { name: '删除' }).click()
    await page.getByRole('alertdialog').getByRole('button', { name: '删除' }).click()
    await until('gone', async () => (await kim.client.get('/v1/workspaces?q=mpi-node')).total === 0, 180)
    expect(
      kubectlWorkspaces('get', 'service', '-l', `idekube.io/workspace in (${nodes.join(',')})`, '-o', 'name').trim(),
    ).toBe('')
  })
})

test(
  'a cluster the worker has no room for is stopped whole',
  { tag: ['@cluster', '@extended'] },
  async ({ platform, admin }) => {
    await platform.settings('cluster', { start_timeout_s: 60 })
    const lee = await platform.user('lee')
    const template = await platform.template(coder(`Crowded ${unique()}`, '', '{cpu: 4, memory: 1Gi, storage: 512Mi}'))

    // Something besides the platform takes the node's room but for one node's.
    const node = kubectl('describe', 'node')
    const [, requested = '0', milli] = /cpu\s+(\d+)(m?)\s+\(/.exec(node) ?? []
    const [, cores = '0'] = /Allocatable:[\s\S]*?cpu:\s+(\d+)/.exec(node) ?? []
    const free = Number(cores) * 1000 - Number(requested) * (milli ? 1 : 1000)
    const placeholder = `e2e-room-${unique()}`
    const made = spawnSync(
      'kubectl',
      [
        '--context',
        context,
        '-n',
        workspacesNamespace,
        'run',
        placeholder,
        '--image=registry.k8s.io/pause:3.10',
        `--overrides={"spec":{"containers":[{"name":"${placeholder}","image":"registry.k8s.io/pause:3.10","resources":{"requests":{"cpu":"${free - 600}m"}}}]}}`,
      ],
      { encoding: 'utf8' },
    )
    expect(made.status, made.stderr).toBe(0)
    platform.later(async () => kubectlWorkspaces('delete', 'pod', placeholder, '--ignore-not-found', '--wait=true'))
    await until(
      'it holds the room',
      () => kubectlWorkspaces('get', 'pod', placeholder, '-o', 'jsonpath={.status.phase}') === 'Running',
    )

    const made2 = await lee.client.post(
      '/v1/clusters',
      { name: 'crowded', template_id: template.id, size: 2, worker_id: (await platform.local()).id },
      201,
    )
    platform.later(forget(admin, made2.id, 'crowded-node'))
    const page = await platform.page(lee.username, lee.password, { locale: 'zh-CN' })
    await test.step('one node waits for room that does not come, and the cluster stops whole', async () => {
      await until('stopped', async () => (await cluster(lee.client, made2.id)).stop_reason === 'unschedulable', 240)
      await until(
        'every node stopped',
        async () => (await cluster(lee.client, made2.id)).phase === 'unschedulable',
        180,
      )
      await page.goto('/clusters')
      await page
        .getByRole('row', { name: /crowded/ })
        .getByText('无法调度')
        .first()
        .waitFor()
      await page.getByText('已停止：未能及时获得足够资源容纳全部节点。').waitFor()
    })
  },
)
