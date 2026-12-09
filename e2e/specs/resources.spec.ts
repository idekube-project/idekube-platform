// Devices in tiers with prices and caps of their own, volume classes and
// shared memory, in Chinese. Charging by tier is the integration tests' part:
// minikube has no devices for a workspace to run with.
import type { Page } from '@playwright/test'
import { administrator } from '../lib/accounts.ts'
import { expect, test, unique, until } from '../lib/fixtures'
import { kubectlWorkspaces } from '../lib/kube'

const pick = async (page: Page, label: string, option: string | RegExp) => {
  await page.getByRole('combobox', { name: label }).click()
  await page.getByRole('option', { name: option }).click()
}
const created = (url: URL) => !url.pathname.endsWith('/new') && !url.pathname.endsWith('/edit')
const podSpec = (workspace: string) =>
  JSON.parse(kubectlWorkspaces('get', 'statefulset', `ws-${workspace}`, '-o', 'json')).spec.template.spec

test(
  'a team runs devices of the tiers it may afford, on volumes of a class',
  { tag: ['@workspaces', '@extended'] },
  async ({ platform, admin }) => {
    await platform.settings('worker', {
      accelerators: [
        {
          name: 't4',
          title: 'NVIDIA T4',
          resource: 'nvidia.com/gpu',
          runtime_class: '',
          node_selector: {},
          tolerations: [],
        },
        {
          name: 'a100',
          title: 'NVIDIA A100',
          resource: 'nvidia.com/gpu',
          runtime_class: '',
          node_selector: { 'gpu-model': 'a100' },
          tolerations: [],
        },
      ],
      volume_classes: [
        { name: 'standard', title: '标准盘', storage_class: '', expandable: false },
        { name: 'fast', title: '高速 SSD', storage_class: 'standard', expandable: false },
      ],
    })
    await platform.settings('billing', {
      prices: { cpu_core: 0.1, memory_gib: 0, storage_gib: 0, gpu: 1, accelerators: { a100: 8 } },
    })
    const erin = await platform.user('erin')
    const personal = (await erin.client.get('/v1/users/me')).personal_team_id
    const name = `Tiers ${unique()}`
    const template = await platform.template(`name: ${name}
description: whoami with optional devices in two tiers.
image: traefik/whoami:v1.10
resources:
  cpu: 500m
  memory: 512Mi
  storage: 128Mi
  shm: 64Mi
  accelerator:
    classes: [t4, a100]
    count: 0
`)
    const zh = { locale: 'zh-CN' }
    const operator = await platform.page(administrator.username, administrator.password, zh)
    const user = await platform.page(erin.username, erin.password, zh)
    const mine = async (name: string) =>
      (await erin.client.get('/v1/workspaces?limit=50')).items.find((w: { name: string }) => w.name === name)
    // What the forms create is deleted, and gone, before the template and the volume.
    const forget = (id: string) =>
      platform.later(async () => {
        await admin.delete(`/v1/workspaces/${id}`)
        await until(
          'gone',
          async () => (await admin.api.get(`/v1/workspaces/${id}`, { headers: admin.headers })).status() === 404,
        )
      })

    await test.step('an operator caps the dear tier for the team', async () => {
      await operator.goto(`/teams/${personal}?tab=quota`)
      await operator.getByText('各档位设备上限').waitFor()
      await operator.getByLabel('GPU', { exact: true }).fill('2')
      await operator.getByLabel('NVIDIA A100').fill('1')
      await operator
        .getByText('各档位设备上限')
        .locator('xpath=ancestor::form')
        .getByRole('button', { name: '保存更改' })
        .click()
      await until('the quota saved', async () => {
        const quota = (await erin.client.get(`/v1/teams/${personal}`)).usage.quota
        return quota.accelerators?.a100 === 1 && quota.gpu === 2
      })
    })

    let volume = ''
    await test.step('the user creates a volume of a class', async () => {
      await user.goto('/volumes/new')
      await user.getByLabel('名称', { exact: true }).fill('data')
      await pick(user, '类别', '高速 SSD')
      // On this cluster, where the test reads the pods.
      await platform.onLocal(user)
      await user.getByRole('button', { name: '创建存储卷' }).click()
      await user.waitForURL(created)
      const data = (await erin.client.get('/v1/volumes?limit=20')).items.find(
        (v: { name: string }) => v.name === 'data',
      )
      volume = data.id
      platform.later(() => admin.delete(`/v1/volumes/${volume}`))
      expect(data.class).toBe('fast')
    })

    let plain = ''
    await test.step('a workspace without devices mounts it, with its shared memory', async () => {
      await user.goto(`/workspaces/new?template=${template.id}`)
      await user.getByRole('radio', { name: new RegExp(name) }).waitFor()
      await user.getByLabel('名称', { exact: true }).fill('plain')
      await user.getByLabel('共享内存').fill('0.125')
      await user.getByRole('button', { name: '挂载存储卷' }).click()
      await pick(user, '存储卷', 'data')
      await platform.onLocal(user)
      await user.getByRole('button', { name: '创建工作空间' }).click()
      await user.waitForURL(created)
      plain = (await mine('plain')).id
      forget(plain)
      await platform.running(erin.client, plain)
      const pod = podSpec(plain)
      expect(pod.volumes.find((v: { name: string }) => v.name === 'shm')?.emptyDir?.sizeLimit).toBe('128Mi')
      const paths = pod.containers
        .find((c: { name: string }) => c.name === 'workspace')
        .volumeMounts.map((m: { mountPath: string }) => m.mountPath)
      expect(paths).toEqual(expect.arrayContaining(['/data', '/home/idekube']))
      expect(JSON.parse(kubectlWorkspaces('get', 'pvc', `vol-${volume}`, '-o', 'json')).spec.storageClassName).toBe(
        'standard',
      )
    })

    await test.step('the dear tier shows its price; no worker here has its devices', async () => {
      await user.goto(`/workspaces/new?template=${template.id}`)
      await user.getByLabel('名称', { exact: true }).fill('dear')
      await user.getByRole('button', { name: '添加加速器' }).click()
      await user.getByRole('combobox', { name: '加速器类型' }).click()
      await user.getByRole('option', { name: /NVIDIA A100 · 每设备每小时 8 额度/ }).click()
      await user.getByRole('spinbutton', { name: '加速器数量' }).fill('1')
      const [response] = await Promise.all([
        user.waitForResponse((r) => r.request().method() === 'POST' && new URL(r.url()).pathname === '/v1/workspaces'),
        user.getByRole('button', { name: '创建工作空间' }).click(),
      ])
      expect((await response.json()).code).toBe('worker_unoffered')
    })

    await test.step('a tier’s cap holds before any worker is looked for', async () => {
      const more = await erin.client.post(
        '/v1/workspaces',
        { name: 'more', template_id: template.id, gpu: 2, accelerator: 'a100' },
        422,
      )
      expect(more.code).toBe('quota_exceeded.gpu:a100')
    })

    await test.step('the running workspace grows its shared memory', async () => {
      await user.goto(`/workspaces/${plain}/edit`)
      await user.getByLabel('共享内存').fill('0.25')
      await user.getByRole('button', { name: '保存更改' }).click()
      await user.waitForURL(created)
      await until(
        'shm resized',
        () => podSpec(plain).volumes.find((v: { name: string }) => v.name === 'shm')?.emptyDir?.sizeLimit === '256Mi',
      )
    })

    await test.step('usage breaks devices down by tier', async () => {
      await user.goto('/')
      await user.getByText('GPU · NVIDIA A100').first().waitFor()
    })

    await test.step('volumes show their class and when they were last used', async () => {
      await user.goto('/volumes')
      await user.getByText('高速 SSD').waitFor()
      await user.getByRole('columnheader', { name: '最近使用' }).waitFor()
      await user.goto(`/volumes/${volume}/edit`)
      await user.getByText('该类别的存储卷不能扩容。').waitFor()
    })
  },
)
