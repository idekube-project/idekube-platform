// A workspace's files and tasks, from the platform's pages, in Chinese.
import { readFileSync } from 'node:fs'
import { expect, test, unique } from '../lib/fixtures'
import { fromPod, inWorkspace, podIP } from '../lib/kube'
import { coder } from '../lib/templates'

test('a person handles a workspace’s files and follows its tasks', { tag: ['@workspaces'] }, async ({ platform }) => {
  // What holds where the network keeps nothing apart: a pod reaches the workspace's.
  await platform.settings('network', { isolation: false })
  const gus = await platform.user('gus')
  const template = await platform.template(
    coder(
      `Files ${unique()}`,
      `tasks:
  - {name: hello, command: echo hello from the task}
  - {name: broken, init: exit 3}
`,
      '{cpu: 1, memory: 2Gi, storage: 2Gi}',
    ),
  )
  const ws = await platform.workspace(gus.client, { name: 'files', template_id: template.id })
  await platform.running(gus.client, ws.id)
  const page = await platform.page(gus.username, gus.password, { locale: 'zh-CN', acceptDownloads: true })
  const drawer = page.getByRole('dialog')
  const content = 'uploaded through the gateway\n'

  await test.step('the panel lists the volumes, then a folder', async () => {
    await page.goto(`/workspaces?ws=${ws.id}`)
    await drawer.getByRole('button', { name: /^\/home\/idekube/ }).click()
    await drawer.getByRole('button', { name: '上传' }).waitFor()
  })

  await test.step('a file goes up, as the workspace’s user', async () => {
    await drawer
      .locator('input[type=file]')
      .setInputFiles({ name: 'notes.txt', mimeType: 'text/plain', buffer: Buffer.from(content) })
    await drawer.getByText('notes.txt').waitFor()
    expect(inWorkspace(ws.id, 'cat', '/home/idekube/notes.txt').stdout).toBe(content)
    expect(inWorkspace(ws.id, 'stat', '-c', '%U', '/home/idekube/notes.txt').stdout.trim()).toBe('idekube')
  })

  await test.step('a folder is made', async () => {
    await drawer.getByRole('button', { name: '新建文件夹' }).click()
    const dialog = page.getByRole('dialog', { name: '新建文件夹' })
    await dialog.getByLabel('名称').fill('data')
    await dialog.getByRole('button', { name: '创建' }).click()
    await drawer.getByRole('button', { name: /^data/ }).waitFor()
  })

  await test.step('a file comes down', async () => {
    const row = drawer.locator('li', { hasText: 'notes.txt' })
    const [download] = await Promise.all([
      page.waitForEvent('download'),
      row.getByRole('button', { name: '下载' }).click(),
    ])
    expect(download.suggestedFilename()).toBe('notes.txt')
    expect(readFileSync((await download.path())!, 'utf8')).toBe(content)
  })

  await test.step('a folder is deleted', async () => {
    await drawer.locator('li', { hasText: /^data/ }).getByRole('button', { name: '删除' }).click()
    await page.getByRole('alertdialog').getByRole('button', { name: '删除' }).click()
    await drawer.getByRole('button', { name: /^data/ }).waitFor({ state: 'detached' })
  })

  await test.step('the tasks show how they ended', async () => {
    const hello = drawer.locator('details', { hasText: 'hello' })
    await hello.getByText('已完成').waitFor()
    await hello.locator('summary').click()
    await hello.getByText('hello from the task').waitFor()
    await drawer.locator('details', { hasText: 'broken' }).getByText('失败 · 3').waitFor()
  })

  await test.step('the sidecar is isolated from other pods and refuses unauthenticated local calls', async () => {
    const ip = podIP(ws.id)
    const external = fromPod(
      'sh',
      '-c',
      `curl -s -o /dev/null -m 3 -w '%{http_code} ' 'http://${ip}:7070/.idekube/api/files?path=/home/idekube'; ` +
        `curl -s -o /dev/null -m 3 -k -w '%{http_code}' 'https://${ip}:7071/agent/v1/revision'`,
    )
    expect(external.stdout.trim(), external.stderr).toBe('000 000')
    const local = inWorkspace(
      ws.id,
      'sh',
      '-c',
      `curl -s -o /dev/null -w '%{http_code} ' 'http://127.0.0.1:7070/.idekube/api/files?path=/home/idekube'; ` +
        `curl -s -o /dev/null -w '%{http_code}' 'http://127.0.0.1:7070/agent/v1/revision'`,
    )
    expect(local.stdout.trim(), local.stderr).toBe('403 404')
  })
})
