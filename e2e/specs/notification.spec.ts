// The notification plugin, turned on from the plugins page, used by an
// administrator in English and a user in Chinese, with Mailpit as the mail
// server.
import { adminPassword, baseURL } from '../lib/environment'
import { expect, test, unique, until, type Json } from '../lib/fixtures'
import { mailpit } from '../lib/services'
import { coderImage } from '../lib/templates'

test('people hear of what concerns them, in their language', async ({ platform, admin }) => {
  await platform.plugin('notification', false)
  const mail = await mailpit(platform)
  const email = `nia-${unique()}@example.test`
  const nia = await platform.user('nia', { email })
  const title = `Maintenance ${unique()}`
  const operator = await platform.page('admin', adminPassword())
  const user = await platform.page(nia.username, nia.password, { locale: 'zh-CN' })

  await test.step('the plugins page turns notifications on', async () => {
    await operator.getByRole('link', { name: 'Plugins' }).click()
    const card = operator.locator('li', { hasText: 'Notifications' })
    await card.getByText('Tells people what concerns them').waitFor()
    await card.getByRole('switch').click()
    await operator.getByText('Notifications is on.').waitFor()
    await card.getByText('On', { exact: true }).waitFor()
    await operator.getByRole('link', { name: 'Announcements' }).waitFor()
  })

  await test.step('the user’s language is remembered', async () => {
    await until('locale zh', async () => (await nia.client.get('/v1/users/me')).locale === 'zh', 30)
  })

  await test.step('an announcement goes to the people chosen, by email too', async () => {
    await operator.getByRole('link', { name: 'Announcements' }).click()
    await operator.getByRole('button', { name: 'New announcement' }).click()
    const dialog = operator.getByRole('dialog', { name: 'New announcement' })
    await dialog.getByLabel('Title').fill(title)
    await dialog.getByLabel('Message').fill('The platform restarts tonight at 22:00.')
    await dialog.getByRole('combobox').click()
    await operator.getByRole('option', { name: 'People' }).click()
    await dialog.getByPlaceholder('Find by name').fill(nia.username)
    await dialog.locator('label', { hasText: nia.username }).getByRole('checkbox').click()
    await dialog.getByText('1 chosen').waitFor()
    await dialog.getByRole('switch').click()
    await dialog.getByRole('button', { name: 'Send' }).click()
    await operator.getByText('The announcement is on its way.').waitFor()
    const row = operator.locator('tr', { hasText: title })
    await row.getByText('1 person').waitFor()
    await row.locator('td').nth(2).getByText('1', { exact: true }).waitFor()
  })

  await test.step('the bell counts it and shows it', async () => {
    await user.reload()
    const bell = user.getByRole('button', { name: '1 条未读通知' })
    await bell.waitFor({ timeout: 70_000 })
    await bell.click()
    await user.getByText(title).waitFor()
    await user.getByRole('link', { name: '查看全部通知' }).click()
    await user.waitForURL('**/notifications')
    await user.getByRole('cell', { name: new RegExp(title) }).waitFor()
    // The bell's panel may still be fading out with a button of the same name.
    await user.getByRole('main').getByRole('button', { name: '全部标为已读' }).click()
    await user.getByRole('button', { name: '通知', exact: true }).waitFor()
  })

  await test.step('the email arrives', async () => {
    let found: { ID: string } | undefined
    await until(
      'the announcement email',
      async () => !!(found = (await mail.to(email)).find((m) => m.Subject.endsWith(title))),
      60,
    )
    const full = await mail.read(found!.ID)
    expect(full.Text).toContain('The platform restarts tonight at 22:00.')
    expect(full.Text).toContain(`${baseURL()}/notifications`)
  })

  await test.step('the profile chooses what comes by email', async () => {
    await user.goto('/profile?tab=notifications')
    await user.getByText(`选择哪些同时发送到 ${email}`).waitFor()
    await user.getByRole('switch', { name: '工作空间因空闲被停止' }).click()
    await user.getByText('偏好已保存。').waitFor()
  })

  await test.step('an idle workspace is stopped and its creator told, in Chinese', async () => {
    const template = await platform.template(
      `name: Idle ${unique()}\nimage: ${coderImage}\nresources: {cpu: 500m, memory: 1Gi, storage: 1Gi}\n`,
    )
    const ws = await platform.workspace(nia.client, {
      name: 'idle',
      template_id: template.id,
      idle_timeout_s: 60,
      storage_mb: 256,
    })
    let told: Json
    await until(
      'the idle notification',
      async () =>
        !!(told = (await nia.client.get('/v1/notifications')).items?.find(
          (n: Json) => n.kind === 'workspace.idle' && n.params.name === 'idle',
        )),
      240,
    )
    expect(told.link).toBe(`/?ws=${ws.id}`)
    await until(
      'the idle email',
      async () => (await mail.to(email)).some((m) => m.Subject.includes('工作空间 idle 已停止')),
      90,
    )
    await user.goto('/')
    await user.getByRole('button', { name: '1 条未读通知' }).click()
    await user.getByText('工作空间 idle 已停止').click()
    await user.waitForURL((url) => url.searchParams.get('ws') === ws.id)
    await user.getByRole('dialog').getByText('idle', { exact: true }).first().waitFor()
  })

  await test.step('turned off, its pages and the bell are gone', async () => {
    await operator.goto('/plugins')
    await operator.locator('li', { hasText: 'Notifications' }).getByRole('switch').click()
    await operator.getByText('Notifications is off.').waitFor()
    await operator.getByRole('link', { name: 'Announcements' }).waitFor({ state: 'detached' })
    await user.goto('/notifications')
    await user.waitForURL((url) => url.pathname === '/')
    await expect(user.getByRole('button', { name: /通知/ })).toHaveCount(0)
    await nia.client.get('/v1/notifications', 404)
  })
})
