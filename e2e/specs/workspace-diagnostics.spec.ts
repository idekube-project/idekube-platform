import { administrator } from '../lib/accounts.ts'
import { expect, test, unique, until } from '../lib/fixtures'
import { inWorkspace, kubectlWorkspaces, pod } from '../lib/kube'
import { coder } from '../lib/templates'

test(
  'the operator sees the actual container exit while the owner sees the public status',
  { tag: ['@workspaces'] },
  async ({ platform, admin }) => {
    const owner = await platform.user()
    const operator = await platform.user('ops', { roles: ['user', 'operator'] })
    const template = await platform.template(coder(`Crash ${unique()}`, 'command: ["/bin/sh", "-c", "exit 23"]'))
    const healthy = await platform.template(coder(`Recovered ${unique()}`))
    const ws = await platform.workspace(owner.client, { name: 'exit-23', template_id: template.id })
    const path = `/v1/workspaces/${ws.id}`
    await until('the worker reports the crash', async () => {
      const seen = await admin.get(path)
      return /workspace CrashLoopBackOff .*exit=23/.test(seen.startup_diagnostic) || seen.phase
    })
    expect(
      kubectlWorkspaces(
        'get',
        'pod',
        pod(ws.id),
        '-o',
        'jsonpath={.status.containerStatuses[?(@.name=="workspace")].lastState.terminated.exitCode}',
      ),
    ).toBe('23')
    expect((await operator.client.get(path)).startup_diagnostic).toContain('exit=23')
    const publicView = await owner.client.get(path)
    expect(publicView).not.toHaveProperty('startup_diagnostic')
    await operator.client.post(`${path}/token`, undefined, 403)
    const page = await platform.page(administrator.username, administrator.password, { locale: 'zh-CN' })
    await page.goto(`/workspaces?ws=${ws.id}`)
    const drawer = page.getByRole('dialog')
    await expect(drawer).toContainText('最近一次启动诊断')
    await expect(drawer).toContainText('exit=23')
    await expect(drawer).toContainText('上次请求启动')
    await expect(drawer).not.toContainText('已运行')
    await owner.client.post(`${path}/stop`)
    await until('stopped', async () => (await admin.get(path)).phase === 'stopped')
    await expect(drawer).toContainText('已停止')
    await expect(drawer).toContainText('exit=23')
    await owner.client.patch(path, { template_id: healthy.id })
    await owner.client.post(`${path}/start`)
    const running = await platform.running(admin, ws.id)
    expect(running).not.toHaveProperty('startup_diagnostic')
    await expect(drawer).toContainText('运行中')
    await expect(drawer).toContainText('已运行')
    await expect(drawer).not.toContainText('最近一次启动诊断')
  },
)

test(
  'mount metadata, team visibility and sidecar errors stay distinguishable',
  { tag: ['@workspaces'] },
  async ({ platform, admin }) => {
    const owner = await platform.user()
    const viewer = await platform.user()
    const team = await owner.client.post('/v1/teams', { name: `Lab ${unique()}` })
    platform.later(() => admin.delete(`/v1/teams/${team.id}`))
    await admin.post(`/v1/teams/${team.id}/members`, { username: viewer.username, role: 'viewer' })
    const template = await platform.template(coder(`Permissions ${unique()}`))
    const ws = await platform.workspace(owner.client, {
      team_id: team.id,
      name: 'permissions',
      template_id: template.id,
    })
    await platform.running(owner.client, ws.id)
    const detail = `/workspaces?ws=${ws.id}`
    const limited = await platform.page(viewer.username, viewer.password)
    await limited.goto(detail)
    await expect(limited.getByRole('dialog')).toContainText('Showing 0 of 1 mount paths')
    await expect(limited.getByRole('dialog')).not.toContainText('No volumes attached')
    const page = await platform.page(owner.username, owner.password)
    const drawer = page.getByRole('dialog')
    const failOnce = () =>
      page.route(
        (url) => url.pathname === '/v1/volumes' && url.searchParams.get('workspace_id') === ws.id,
        (route) => {
          const url = new URL(route.request().url())
          url.searchParams.set('limit', '501')
          return route.continue({ url: url.href })
        },
        { times: 1 },
      )
    await failOnce()
    await page.goto(detail)
    await expect(drawer).toContainText('Could not load workspace mounts')
    await expect(drawer).toContainText('HTTP 422')
    await expect(drawer).toContainText('X-Request-ID')
    await expect(drawer).not.toContainText('No volumes attached')
    await drawer.getByRole('alert').getByRole('button', { name: 'Try again' }).click()
    await expect(drawer.locator('li').filter({ hasText: 'permissions home' })).toContainText('/home/idekube')
    const locked = inWorkspace(ws.id, 'mkdir', '-m', '000', '/home/idekube/locked')
    expect(locked.status, locked.stderr).toBe(0)
    await drawer.getByRole('button', { name: /^\/home\/idekube/ }).click()
    await drawer.getByRole('button', { name: /^locked/ }).click()
    await expect(drawer).toContainText('HTTP 403')
    await expect(drawer).toContainText('permission denied')
    expect(inWorkspace(ws.id, 'chmod', '755', '/home/idekube/locked').status).toBe(0)
    await drawer.getByRole('alert').getByRole('button', { name: 'Try again' }).click()
    await expect(drawer).toContainText('This folder is empty.')
    await failOnce()
    await page.goto(`/workspaces/${ws.id}/edit`)
    await expect(page.getByText('Could not load workspace mounts')).toBeVisible()
    await expect(page.getByRole('button', { name: 'Save changes' })).toHaveCount(0)
    await page.getByRole('button', { name: 'Try again' }).click()
    await expect(page.getByRole('combobox', { name: 'Volume', exact: true })).toContainText('permissions home')
  },
)
