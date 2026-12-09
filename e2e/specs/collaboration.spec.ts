// Working together, in Chinese: a team invites a member who accepts, limits
// what each member makes, and a volume shared with the team is cloned by a
// member into one of their own, with what it held. Those who oversee every
// team see all of it at once.
import { administrator } from '../lib/accounts.ts'
import { expect, test, unique, until } from '../lib/fixtures'
import { inWorkspace } from '../lib/kube'
import { coder } from '../lib/templates'

test(
  'a member joins by invitation and clones a volume shared with the team',
  { tag: ['@teams', '@extended'] },
  async ({ platform, admin }) => {
    await platform.sharedVolumes()
    const owner = await platform.user('owner')
    const member = await platform.user('member')
    const team = await owner.client.post('/v1/teams', { name: `Lab ${unique()}` }, 201)
    platform.later(() => admin.delete(`/v1/teams/${team.id}`))
    const template = await platform.template(coder(`Collab ${unique()}`))
    const ownerPage = await platform.page(owner.username, owner.password, { locale: 'zh-CN' })
    const memberPage = await platform.page(member.username, member.password, { locale: 'zh-CN' })

    await test.step('the owner finds the member by name and invites them', async () => {
      await ownerPage.goto(`/teams/${team.id}?tab=members`)
      await ownerPage.getByRole('button', { name: '邀请成员' }).click()
      const dialog = ownerPage.getByRole('dialog')
      await dialog.getByLabel('邀请谁').fill(member.username.slice(0, 10))
      await dialog.getByRole('button', { name: new RegExp(member.username) }).click()
      await dialog.getByRole('button', { name: '发送邀请' }).click()
      await ownerPage.getByText('待接受的邀请').waitFor()
    })

    await test.step('the member accepts and is in the team', async () => {
      await memberPage.goto('/invitations')
      await memberPage.getByText(team.name).waitFor()
      await memberPage.getByRole('button', { name: '接受' }).click()
      await memberPage.waitForURL(new RegExp(`/teams/${team.id}`))
      expect((await member.client.get(`/v1/teams/${team.id}`)).my_role).toBe('member')
    })

    await test.step('the owner limits what each member makes', async () => {
      await ownerPage.goto(`/teams/${team.id}?tab=settings`)
      const section = ownerPage.getByRole('region', { name: '成员配额' })
      await section.getByLabel('工作空间').fill('1')
      await section.getByRole('button', { name: '保存' }).click()
      await until('saved', async () => (await owner.client.get(`/v1/teams/${team.id}`)).member_quota?.workspaces === 1)
    })

    // The owner's dataset, with something in it.
    const local = await platform.worker('local')
    const datasets = await owner.client.post(
      '/v1/volumes',
      { name: 'datasets', size_mb: 256, class: 'shared', worker_id: local.id },
      201,
    )
    platform.later(() => admin.delete(`/v1/volumes/${datasets.id}`))
    const writer = await platform.workspace(owner.client, {
      name: 'writer',
      template_id: template.id,
      volumes: [{ volume_id: datasets.id, mount_path: '/data' }],
    })
    await platform.running(owner.client, writer.id)
    await until('written', () => inWorkspace(writer.id, 'sh', '-c', 'echo 42 > /data/answer').status === 0, 120)

    await test.step('the owner shares it with the team, read-only', async () => {
      await ownerPage.goto(`/volumes/${datasets.id}/edit`)
      await ownerPage.getByRole('combobox', { name: '团队' }).click()
      await ownerPage.getByRole('option', { name: team.name }).click()
      await ownerPage.getByRole('button', { name: '共享', exact: true }).click()
      await until('shared', async () => (await owner.client.get(`/v1/volumes/${datasets.id}`)).shares.length === 1)
    })

    let clone = ''
    await test.step('the member finds it under the team and clones it', async () => {
      await memberPage.evaluate((id) => localStorage.setItem('idekube.team', id), team.id)
      await memberPage.goto('/volumes?view=shared')
      const row = memberPage.getByRole('row', { name: /datasets/ })
      await row.getByRole('button', { name: '克隆' }).click()
      const dialog = memberPage.getByRole('dialog')
      await dialog.getByLabel('名称').fill('my-datasets')
      await dialog.getByRole('button', { name: '克隆' }).click()
      await until(
        'cloned',
        async () => {
          const mine = await member.client.get(`/v1/volumes?team_id=${team.id}&q=my-datasets`)
          clone = mine.items[0]?.id ?? ''
          return mine.items[0]?.phase === 'ready'
        },
        300,
      )
      platform.later(() => admin.delete(`/v1/volumes/${clone}`))
    })

    await test.step('the clone holds what the dataset held, and is the member’s to change', async () => {
      const reader = await platform.workspace(member.client, {
        name: 'reader',
        template_id: template.id,
        team_id: team.id,
        volumes: [{ volume_id: clone, mount_path: '/mine' }],
      })
      await platform.running(member.client, reader.id)
      await until('copied', () => inWorkspace(reader.id, 'cat', '/mine/answer').stdout.trim() === '42', 60)
      expect(inWorkspace(reader.id, 'sh', '-c', 'echo mine > /mine/answer').status).toBe(0)
      // One workspace is all a member may have in the team.
      const more = await member.client.call(
        'POST',
        '/v1/workspaces',
        { name: 'more', template_id: template.id, team_id: team.id, start: false },
        422,
      )
      expect(more.code).toBe('member_quota_exceeded.workspaces')
    })
  },
)

test(
  'those who oversee every team see all their workspaces at once',
  { tag: ['@teams', '@extended'] },
  async ({ platform }) => {
    const page = await platform.page(administrator.username, administrator.password, { locale: 'zh-CN' })
    await page.goto('/')
    await page.getByRole('button', { name: '切换团队' }).click()
    await page.getByRole('dialog', { name: '切换团队' }).getByRole('button', { name: '所有团队' }).click()
    await page.getByRole('columnheader', { name: '团队 / 创建者' }).waitFor()
    await page.goto('/volumes')
    await page.getByRole('columnheader', { name: '团队' }).waitFor()
  },
)
