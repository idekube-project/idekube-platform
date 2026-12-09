// Templates, in Chinese: written in the editor with problems located by line,
// reviewed before anyone runs them, run, and reached over SSH.
import type { Page } from '@playwright/test'
import { administrator } from '../lib/accounts.ts'
import { expect, test, unique, until } from '../lib/fixtures'
import { kubectlWorkspaces } from '../lib/kube'
import { newKey, ssh } from '../lib/ssh'
import { coderImage } from '../lib/templates'

const typeDocument = async (page: Page, text: string) => {
  await page.locator('.cm-content').first().click()
  await page.keyboard.press('Control+A')
  await page.keyboard.press('Delete')
  await page.keyboard.insertText(text)
}

test(
  'an author writes a template that a reviewer publishes and a workspace runs',
  { tag: ['@templates'] },
  async ({ platform, admin }) => {
    const dana = await platform.user('dana')
    const key = newKey('dana@laptop')
    await dana.client.confirm()
    await dana.client.post('/v1/users/me/ssh-keys', { public_key: key.public }, 201)
    const name = `Coder e2e ${unique()}`
    const source = `# e2e: the smallest idekube-container image
name: ${name}
description: VS Code from the coder-base image.
tags: [vscode, e2e]
image: ${coderImage}

resources:
  cpu: 1
  memory: 2Gi
  storage: 2Gi
  shm: 256Mi

endpoints:
  - name: VS Code
    path: /coder/
  - name: SSH
    path: /ssh
    protocol: ssh
x-note: kept as written
`
    const zh = { locale: 'zh-CN' }
    const author = await platform.page(dana.username, dana.password, zh)
    const reviewer = await platform.page(administrator.username, administrator.password, zh)
    let templateId = ''

    await test.step('the author starts from an example', async () => {
      await author.goto('/templates')
      await author.getByRole('link', { name: '新建模板' }).first().click()
      await author.waitForURL(/\/templates\/new/)
      await author.locator('.cm-content').getByText('idekube-container-coder:conda').first().waitFor()
      await author.getByText('没有问题').waitFor()
      await author.getByRole('combobox', { name: '从示例开始' }).click()
      await author.getByRole('option', { name: 'JupyterLab' }).click()
      await author.locator('.cm-content').getByText('jupyter-base').first().waitFor()
    })

    await test.step('problems are located by line', async () => {
      await typeDocument(author, 'name: broken\nimage: nginx\nport: high\nresources:\n  memory: 4096\ntaks: [x]\n')
      await author.getByText('第 3 行').waitFor()
      await author.getByText('第 6 行').waitFor()
      await author.locator('.cm-lint-marker-error').first().waitFor()
    })

    await test.step('the author saves and submits', async () => {
      await typeDocument(author, source)
      await author.getByText('没有问题').waitFor()
      await author.locator('aside').getByText(name).waitFor()
      await author.getByRole('button', { name: '保存并提交' }).click()
      await author.waitForURL(/\/templates\/[0-9a-f-]{36}$/)
      templateId = author.url().split('/').pop()!
      platform.later(() => admin.delete(`/v1/templates/${templateId}`))
      await author.getByText('审核中').first().waitFor()
      await author.getByText('尚未发布').waitFor()
    })

    await test.step('unpublished, it is only in the team’s list', async () => {
      await author.goto('/templates')
      await expect(author.getByText(name)).toHaveCount(0)
      await author.getByRole('tab', { name: '本团队' }).click()
      await author.getByRole('cell', { name: new RegExp(`^${name}`) }).waitFor()
    })

    await test.step('a reviewer approves it and shares it', async () => {
      await reviewer.goto('/templates?view=review')
      await reviewer.getByRole('cell', { name: new RegExp(name) }).click()
      await reviewer.waitForURL(`**/templates/${templateId}`)
      await reviewer.locator('.cm-content').getByText('coder-base:v0.8.3').waitFor()
      await expect(reviewer.locator('.cm-changedLine'), 'a first revision is no diff').toHaveCount(0)
      await reviewer.getByRole('button', { name: '通过', exact: true }).click()
      const dialog = reviewer.getByRole('dialog')
      await dialog.getByLabel('给作者的说明').fill('镜像固定了版本，看起来不错')
      await dialog.getByRole('button', { name: '通过', exact: true }).click()
      await reviewer.getByText('已发布', { exact: true }).waitFor()
      await reviewer.getByRole('button', { name: '更多操作' }).click()
      await reviewer.getByRole('menuitem', { name: '分享给所有人' }).click()
      await reviewer.getByText('所有人', { exact: true }).waitFor()
    })

    let workspaceId = ''
    await test.step('the author creates a workspace from it', async () => {
      await author.goto('/templates')
      await author.getByRole('link', { name: new RegExp(name) }).click()
      await author.getByRole('link', { name: '创建工作空间' }).click()
      await author.waitForURL(/\/workspaces\/new\?template=/)
      await author.getByRole('radio', { name: new RegExp(name) }).waitFor()
      await author.getByLabel('名称', { exact: true }).fill('e2e-coder')
      await platform.onLocal(author)
      await author.getByRole('button', { name: '创建工作空间' }).click()
      await author.waitForURL((url) => !url.pathname.startsWith('/workspaces/new'))
      const created = (await dana.client.get('/v1/workspaces?limit=50')).items.find(
        (w: { name: string }) => w.name === 'e2e-coder',
      )
      workspaceId = created.id
      platform.later(async () => {
        await admin.delete(`/v1/workspaces/${workspaceId}`)
        await until(
          'the workspace gone',
          async () =>
            (await admin.api.get(`/v1/workspaces/${workspaceId}`, { headers: admin.headers })).status() === 404,
        )
      })
      expect(created.template_revision).toBe(1)
      await platform.running(dana.client, workspaceId)
    })

    await test.step('its pod is ready on /health and has its shared memory', async () => {
      const deployment = JSON.parse(kubectlWorkspaces('get', 'statefulset', `ws-${workspaceId}`, '-o', 'json'))
      const container = deployment.spec.template.spec.containers.find((c: { name: string }) => c.name === 'workspace')
      expect(container.readinessProbe.httpGet?.path).toBe('/health')
      expect(container.volumeMounts.some((m: { mountPath: string }) => m.mountPath === '/dev/shm')).toBe(true)
    })

    await test.step('its drawer lists the endpoints and opens VS Code', async () => {
      await author.goto(`/workspaces?ws=${workspaceId}`)
      const dialog = author.getByRole('dialog')
      await dialog.getByRole('button', { name: 'VS Code' }).waitFor()
      await dialog.getByText(`Host idekube-${workspaceId}`).waitFor()
      const [tab] = await Promise.all([
        author.waitForEvent('popup'),
        dialog.getByRole('button', { name: 'VS Code' }).click(),
      ])
      await tab.waitForURL(/\/coder\//)
      await tab.waitForSelector('.monaco-workbench', { timeout: 60_000 })
      await tab.close()
    })

    await test.step('SSH goes through the WebSocket tunnel with the profile’s key', async () => {
      const out = ssh(await dana.client.get(`/v1/workspaces/${workspaceId}`), key, 'whoami')
      expect(out.stdout.trim(), out.stderr).toBe('idekube')
    })

    await test.step('a second revision is rejected with a note', async () => {
      await author.goto(`/templates/${templateId}/edit`)
      await author.locator('.cm-content').getByText('memory: 2Gi').waitFor()
      await typeDocument(author, source.replace('memory: 2Gi', 'memory: 3Gi'))
      await author.getByText('没有问题').waitFor()
      await author.getByRole('button', { name: '保存并提交' }).click()
      await author.waitForURL(`**/templates/${templateId}`)
      await reviewer.goto(`/templates/${templateId}`)
      await reviewer.locator('.cm-deletedChunk').first().waitFor()
      await reviewer.getByRole('button', { name: '驳回', exact: true }).click()
      await reviewer.getByRole('dialog').getByLabel('给作者的说明').fill('内存保持 2Gi')
      await reviewer.getByRole('dialog').getByRole('button', { name: '驳回', exact: true }).click()
      await author.reload()
      await author.getByText('“内存保持 2Gi”').waitFor()
      await author.getByText('驳回了修订 #2').waitFor()
    })
  },
)
