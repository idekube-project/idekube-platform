// A volume moved to the object store and back: what it held is there again,
// and while it is archived it holds no claim on its worker.
import { expect, test, unique, until } from '../lib/fixtures'
import { inWorkspace, kubectlWorkspaces } from '../lib/kube'
import { coder } from '../lib/templates'

test(
  'a volume is archived and restored with what it held',
  { tag: ['@workspaces', '@extended', '@services'] },
  async ({ platform, admin }) => {
    const ana = await platform.user('ana')
    const local = await platform.worker('local')
    const volume = await ana.client.post(
      '/v1/volumes',
      { name: `data-${unique()}`, size_mb: 512, worker_id: local.id },
      201,
    )
    platform.later(() => admin.delete(`/v1/volumes/${volume.id}`))
    const template = await platform.template(coder(`Archive ${unique()}`))
    const ws = await platform.workspace(ana.client, {
      name: 'keeper',
      template_id: template.id,
      volumes: [{ volume_id: volume.id, mount_path: '/data' }],
    })
    await platform.running(ana.client, ws.id)
    // More than one part of a transfer, and a small file besides.
    const wrote = inWorkspace(
      ws.id,
      'sh',
      '-c',
      'echo 42 > /data/answer && head -c 80000000 /dev/urandom > /data/big && sha256sum /data/big | cut -d" " -f1',
    )
    expect(wrote.status, wrote.stderr).toBe(0)
    const digest = wrote.stdout.trim()
    const phase = async () => (await ana.client.get(`/v1/volumes/${volume.id}`)).phase
    const claims = () => kubectlWorkspaces('get', 'pvc', '-o', 'name')

    await test.step('stopped, its workspace lets it be archived, and its claim goes', async () => {
      expect((await ana.client.call('POST', `/v1/volumes/${volume.id}/archive`, undefined, 409)).code).toBe(
        'volume_in_use',
      )
      await ana.client.post(`/v1/workspaces/${ws.id}/stop`)
      await until('stopped', async () => (await ana.client.get(`/v1/workspaces/${ws.id}`)).phase === 'stopped', 120)
      await ana.client.post(`/v1/volumes/${volume.id}/archive`)
      await until('archived', async () => (await phase()) === 'archived', 300)
      expect((await ana.client.get(`/v1/volumes/${volume.id}`)).archived_mb).toBeGreaterThan(50)
      await until('its claim gone', () => !claims().includes(volume.id), 60)
      expect((await ana.client.call('POST', `/v1/workspaces/${ws.id}/start`, undefined, 409)).code).toBe(
        'volume_archived',
      )
    })

    await test.step('the page shows it archived', async () => {
      const page = await platform.page(ana.username, ana.password, { locale: 'en-US' })
      await page.goto('/volumes')
      await page.getByRole('button', { name: 'Archived' }).click()
      const row = page.getByRole('row', { name: new RegExp(volume.name) })
      await row.getByText('Archived').waitFor()
      await row.getByRole('button', { name: 'Restore' }).waitFor()
    })

    await test.step('restored, it holds what it held', async () => {
      await ana.client.post(`/v1/volumes/${volume.id}/restore`)
      await until('ready', async () => (await phase()) === 'ready', 300)
      await ana.client.post(`/v1/workspaces/${ws.id}/start`)
      await platform.running(ana.client, ws.id)
      expect(inWorkspace(ws.id, 'cat', '/data/answer').stdout.trim()).toBe('42')
      expect(inWorkspace(ws.id, 'sh', '-c', 'sha256sum /data/big | cut -d" " -f1').stdout.trim()).toBe(digest)
    })
  },
)
