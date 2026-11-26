// A second worker: choosing where things go, its own gateway, and losing it.
import { chromium } from '@playwright/test'
import { kubectlOn, second } from '../lib/environment'
import { expect, test, unique, until } from '../lib/fixtures'
import { coder } from '../lib/templates'

test(
  'people choose the worker their workspaces and volumes go to',
  { tag: ['@workers', '@extended', '@multi-worker'] },
  async ({ platform, admin }) => {
    const other = await platform.worker(second.worker)
    const local = await platform.worker('local')
    await platform.uncordon(other)
    const hal = await platform.user('hal')
    const name = `Placed ${unique()}`
    const template = await platform.template(coder(name, '', '{cpu: 1, memory: 2Gi, storage: 1Gi}'))
    const page = await platform.page(hal.username, hal.password, { locale: 'zh-CN' })
    const mine = async (kind: string, name: string) =>
      (await hal.client.get(`/v1/${kind}?q=${encodeURIComponent(name)}`)).items.find(
        (x: { name: string }) => x.name === name,
      )
    const forget = (id: string) =>
      platform.later(async () => {
        await admin.delete(`/v1/workspaces/${id}`)
        await until(
          'gone',
          async () => (await admin.api.get(`/v1/workspaces/${id}`, { headers: admin.headers })).status() === 404,
          180,
        )
      })
    const chooseWorker = async (title: string) => {
      await page.getByLabel('工作节点').click()
      await page.getByRole('option', { name: title }).click()
    }

    let there: { id: string; worker: { id: string } } | undefined
    await test.step('the form places a workspace on the chosen worker', async () => {
      await page.goto('/workspaces/new')
      await page.getByRole('radio', { name: new RegExp(name) }).click()
      await page.getByLabel('名称', { exact: true }).fill('there')
      await chooseWorker(other.title)
      await page.getByRole('button', { name: '创建工作空间' }).click()
      await until('listed', async () => !!(there = await mine('workspaces', 'there')), 20)
      forget(there!.id)
      expect(there!.worker.id).toBe(other.id)
    })

    await test.step('it opens through that worker’s own gateway', async () => {
      await platform.running(hal.client, there!.id)
      const opened = await hal.client.post(`/v1/workspaces/${there!.id}/session`, { path: '/coder/' })
      const origin = `${other.scheme}://${there!.id}.${other.domain}`
      expect(opened.url.startsWith(`${origin}/`), opened.url).toBe(true)
      // Chrome's HTTPS-First mode stops plain HTTP at an interstitial a person would click through.
      const browser = await chromium.launch({
        channel: 'chrome',
        args: [
          '--disable-features=HttpsFirstBalancedModeAutoEnable,HttpsUpgrades,HttpsFirstModeV2ForTypicallySecureUsers',
        ],
      })
      platform.later(() => browser.close())
      const editor = await (await browser.newContext()).newPage()
      await editor.goto(opened.url)
      await editor.waitForSelector('.monaco-workbench', { timeout: 90_000 })
      const session = (await editor.context().cookies(origin)).find((c) => c.name === 'idekube_ws')
      expect(session?.httpOnly).toBe(true)
      expect(session?.secure).toBe(other.scheme === 'https')
    })

    if (other.scheme === 'http') {
      await test.step('the drawer says why it cannot show the files', async () => {
        await page.goto(`/workspaces?ws=${there!.id}`)
        const drawer = page.getByRole('dialog')
        await drawer.getByText(other.title).first().waitFor()
        await drawer.getByText('未启用 HTTPS').waitFor()
      })
    }

    let shared: { id: string; worker_id: string } | undefined
    await test.step('a volume is made on the chosen worker', async () => {
      await page.goto('/volumes/new')
      await page.getByLabel('名称', { exact: true }).fill('shared')
      await chooseWorker(other.title)
      await page.getByRole('button', { name: '创建存储卷' }).click()
      await until('listed', async () => !!(shared = await mine('volumes', 'shared')), 20)
      platform.later(() => admin.delete(`/v1/volumes/${shared!.id}`))
      expect(shared!.worker_id).toBe(other.id)
    })

    await test.step('the volume a new workspace mounts decides its worker', async () => {
      await page.goto('/workspaces/new')
      await page.getByRole('radio', { name: new RegExp(name) }).click()
      await chooseWorker(local.title)
      // Only volumes of the chosen worker are offered: here, none...
      await page.getByText('团队没有可挂载的存储卷。').waitFor()
      // ...and with the choice left open, the volume decides.
      await chooseWorker('自动选择')
      await page.getByRole('button', { name: '挂载存储卷' }).click()
      await page.getByRole('combobox', { name: '存储卷' }).click()
      await page.getByRole('option', { name: 'shared' }).click()
      await expect(page.getByLabel('工作节点')).toBeDisabled()
      await expect(page.getByLabel('工作节点')).toContainText(other.title)
      await page.getByText('所挂载存储卷所在的工作节点').waitFor()
    })

    await test.step('a workspace of another worker cannot mount it', async () => {
      const here = await platform.workspace(hal.client, {
        name: 'here',
        template_id: template.id,
        worker_id: local.id,
        start: false,
      })
      const refused = await hal.client.put(
        `/v1/workspaces/${here.id}/mounts`,
        { mounts: [{ volume_id: shared!.id, mount_path: '/data' }] },
        422,
      )
      expect(refused.code).toBe('volume_elsewhere')
    })

    await test.step('a cordoned worker is not offered', async () => {
      await admin.patch(`/v1/workers/${other.id}`, { state: 'cordoned' })
      await page.goto('/workspaces/new')
      await page.getByLabel('工作节点').click()
      await page.getByRole('option', { name: local.title }).waitFor()
      await expect(page.getByRole('option', { name: other.title })).toHaveCount(0)
      await page.keyboard.press('Escape')
      const refused = await hal.client.post(
        '/v1/workspaces',
        { name: 'x', template_id: template.id, worker_id: other.id },
        409,
      )
      expect(refused.code).toBe('worker_cordoned')
      await admin.patch(`/v1/workers/${other.id}`, { state: 'active' })
    })

    await test.step('its workspaces turn unreachable while it is gone, and come back', async () => {
      const phase = async () => (await hal.client.get(`/v1/workspaces/${there!.id}`)).phase
      kubectlOn(second, 'scale', `deploy/${second.agent}`, '--replicas=0')
      platform.later(async () => kubectlOn(second, 'scale', `deploy/${second.agent}`, '--replicas=2'))
      await until('offline', async () => !(await hal.client.get(`/v1/workspaces/${there!.id}`)).worker.online, 180)
      await page.goto(`/workspaces?ws=${there!.id}`)
      await page.getByRole('dialog').getByText('所在工作节点已离线').waitFor()
      await until('unreachable', async () => (await phase()) === 'unreachable', 480)
      kubectlOn(second, 'scale', `deploy/${second.agent}`, '--replicas=2')
      await until('running again', async () => (await phase()) === 'running', 240)
    })
  },
)
