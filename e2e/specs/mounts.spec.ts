// Volumes several workspaces mount, read-only or not, and a volume placed
// by the first workspace that mounts it, from the edit page, in Chinese.
import { expect, test, until } from '../lib/fixtures'
import { inWorkspace } from '../lib/kube'
import { coder } from '../lib/templates'

test('workspaces share a volume, one of them read-only', { tag: ['@workspaces'] }, async ({ platform, admin }) => {
  await platform.sharedVolumes()
  const ivy = await platform.user('ivy')
  const template = await platform.template(coder(`Mounts ${Date.now() % 100000}`))
  const page = await platform.page(ivy.username, ivy.password, { locale: 'zh-CN' })
  const volume = async (name: string, klass: string) => {
    const made = await ivy.client.post('/v1/volumes', { name, size_mb: 256, class: klass })
    platform.later(() => admin.delete(`/v1/volumes/${made.id}`))
    return made
  }
  const workspace = (name: string, more: Record<string, unknown> = {}) =>
    platform.workspace(ivy.client, { name, template_id: template.id, ...more })

  const datasets = await volume('datasets', 'shared')
  const scratch = await volume('scratch', 'standard')
  await test.step('a volume made without a worker waits for its first workspace', async () => {
    expect(datasets.phase).toBe('unbound')
    expect(datasets.worker_id).toBeNull()
    await page.goto('/volumes')
    await page
      .getByRole('row', { name: /datasets/ })
      .getByText('待定')
      .waitFor()
  })

  const one = await workspace('one')
  await platform.running(ivy.client, one.id)
  await test.step('the edit page mounts it on a running workspace, which restarts', async () => {
    await page.goto(`/workspaces/${one.id}/edit`)
    await page.getByText('工作空间正在运行，修改资源会使其重启。').waitFor()
    await page.getByRole('button', { name: '挂载存储卷' }).click()
    await page.getByRole('combobox', { name: '存储卷' }).last().click()
    // A volume no other workspace mounts is offered as well.
    await page.getByRole('option', { name: 'scratch' }).waitFor()
    await page.getByRole('option', { name: 'datasets · 共享' }).click()
    await page.getByRole('button', { name: '保存更改' }).click()
    await until(
      'placed with it',
      async () => (await ivy.client.get(`/v1/volumes/${datasets.id}`)).worker_id === one.worker.id,
    )
    await until('mounted', () => inWorkspace(one.id, 'sh', '-c', 'echo shared > /data/hello').status === 0, 300)
  })

  await ivy.client.put(`/v1/workspaces/${one.id}/mounts`, {
    mounts: [
      ...(await ivy.client.get(`/v1/volumes?workspace_id=${one.id}`)).items.map(
        (v: { id: string; mounts: { workspace_id: string; mount_path: string }[] }) => ({
          volume_id: v.id,
          mount_path: v.mounts.find((m) => m.workspace_id === one.id)!.mount_path,
        }),
      ),
      { volume_id: scratch.id, mount_path: '/scratch' },
    ],
  })
  const two = await workspace('two', { volumes: [{ volume_id: datasets.id, mount_path: '/data', read_only: true }] })
  await platform.running(ivy.client, two.id)

  await test.step('another workspace reads it, and may not write it', async () => {
    expect(inWorkspace(two.id, 'cat', '/data/hello').stdout).toBe('shared\n')
    expect(inWorkspace(two.id, 'sh', '-c', 'echo no > /data/other').status).not.toBe(0)
  })

  await test.step('a volume that is not shared is offered to one workspace alone', async () => {
    await page.goto(`/workspaces/${two.id}/edit`)
    // A shared volume may still be mounted again (e.g. under another sub-path),
    // while non-shared volumes mounted elsewhere or already on this workspace are excluded.
    await page.getByRole('combobox', { name: '存储卷' }).first().waitFor()
    await page.getByRole('button', { name: '挂载存储卷' }).click()
    await page.getByRole('combobox', { name: '存储卷' }).last().click()
    await page.getByRole('option', { name: 'datasets · 共享' }).waitFor()
    await expect(page.getByRole('option', { name: 'scratch' })).toHaveCount(0)
    await expect(page.getByRole('option', { name: 'two home' })).toHaveCount(0)
    await page.keyboard.press('Escape')
    await page.getByRole('button', { name: '移除' }).last().click()
  })

  await test.step('the drawer lists the mounts, the read-only one so marked', async () => {
    await page.goto(`/workspaces?ws=${two.id}`)
    const drawer = page.getByRole('dialog')
    const row = drawer.locator('li', { hasText: 'datasets' })
    await row.getByText('只读').waitFor()
    await row.getByText('/data').waitFor()
    await drawer.getByRole('link', { name: '编辑挂载' }).waitFor()
    // The drawer asks the workspace for its tasks as long as it is open,
    // which it is not to do once the workspace is deleted below.
    await page.close()
  })
})
