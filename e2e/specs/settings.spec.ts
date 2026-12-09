// The settings page edits a section as a form: numbers in units, a fold for
// what few need, fields that matter only under another's value, YAML where
// a form will not do, and a reset where something was set by hand.
import { administrator } from '../lib/accounts.ts'
import { expect, test, until, type Json } from '../lib/fixtures'

test('an operator edits settings as a form', { tag: ['@core'] }, async ({ platform, admin }) => {
  const section = async (name: string) => (await admin.get('/v1/settings')).find((s: Json) => s.name === name)
  // Put back as it was, whatever the steps change.
  await platform.settings('workspaces', { idle_timeout_s: (await section('workspaces')).value.idle_timeout_s })
  const page = await platform.page(administrator.username, administrator.password, { locale: 'zh-CN' })

  await test.step('a timeout is written in hours', async () => {
    await page.goto('/settings?section=workspaces')
    await page.getByLabel('空闲多久后停止', { exact: true }).fill('2')
    await page.getByRole('combobox', { name: '空闲多久后停止的单位' }).click()
    await page.getByRole('option', { name: '小时' }).click()
    await page.getByRole('button', { name: '保存更改' }).click()
    await until('the timeout saved', async () => (await section('workspaces')).value.idle_timeout_s === 7200)
  })

  await test.step('what was set by hand resets', async () => {
    await page.getByRole('button', { name: '恢复默认' }).click()
    await page.getByRole('alertdialog').getByRole('button', { name: '恢复默认' }).click()
    await until('the override gone', async () => !(await section('workspaces')).overridden.includes('idle_timeout_s'))
    await expect(page.getByRole('button', { name: '恢复默认' })).toBeHidden()
  })

  await test.step('a whole section reads as YAML', async () => {
    await page.getByRole('button', { name: 'YAML' }).click()
    await expect(page.getByRole('textbox', { name: '工作空间' })).toContainText('idle_timeout_s:')
  })

  await test.step('what few need stays folded', async () => {
    await page.goto('/settings?section=logging')
    await expect(page.getByLabel('慢请求阈值', { exact: true })).toBeHidden()
    await page.getByRole('button', { name: /^高级设置/ }).click()
    await expect(page.getByLabel('慢请求阈值', { exact: true })).toBeVisible()
  })

  await test.step('Turnstile’s keys show once it asks for a challenge', async () => {
    await page.goto('/settings?section=security')
    await expect(page.getByLabel('站点密钥')).toBeHidden()
    await page.getByRole('combobox', { name: '验证服务商' }).click()
    await page.getByRole('option', { name: 'Cloudflare Turnstile' }).click()
    await expect(page.getByLabel('站点密钥')).toBeVisible()
    await page.getByRole('button', { name: '放弃更改' }).click()
  })

  await test.step('a volume class is edited beside the list', async () => {
    await page.goto('/settings?section=worker')
    await page.getByRole('listitem').filter({ hasText: 'standard' }).getByRole('button', { name: '编辑' }).click()
    await expect(page.getByRole('dialog').getByLabel('名称', { exact: true })).toHaveValue('standard')
  })
})
