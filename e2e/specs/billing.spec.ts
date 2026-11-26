// Billing in Chinese: an administrator makes a plan that shared teams have by
// default, a team asks for credits (without picking expiry), and the
// administrator approves with an expiry.
import { administrator } from '../lib/accounts.ts'
import { expect, test, unique, type Json } from '../lib/fixtures'

test(
  'a team has the default plan, asks for credits and is given them',
  { tag: ['@teams', '@extended'] },
  async ({ platform, admin }) => {
    const plan = `Course ${unique()}`
    const owner = await platform.user('pia')
    const operator = await platform.page(administrator.username, administrator.password, {
      locale: 'zh-CN',
    })
    const user = await platform.page(owner.username, owner.password, { locale: 'zh-CN' })
    platform.later(async () => {
      const made = (await admin.get('/v1/plans')).find((p: Json) => p.name === plan)
      if (made) await admin.delete(`/v1/plans/${made.id}`)
    })

    await test.step('the administrator makes a plan for shared teams', async () => {
      await operator.goto('/billing')
      await operator.getByRole('button', { name: '新建套餐' }).click()
      const dialog = operator.getByRole('dialog')
      await dialog.getByLabel('名称').fill(plan)
      await dialog.getByRole('combobox').click()
      await operator.getByRole('option', { name: '共享团队' }).click()
      await dialog.getByRole('switch').first().click()
      await dialog.getByLabel('工作空间').fill('20')
      await dialog.getByRole('button', { name: '保存更改' }).click()
      await operator
        .getByRole('row', { name: new RegExp(plan) })
        .getByText('默认 · 共享')
        .waitFor()
    })

    const team = await owner.client.post('/v1/teams', { name: `Lab ${unique()}` }, 201)
    platform.later(() => admin.delete(`/v1/teams/${team.id}`))

    await test.step('a new shared team has it, and asks for credits without choosing expiry', async () => {
      await user.goto(`/teams/${team.id}?tab=quota`)
      await user.getByText(`套餐 ${plan}`).waitFor()
      await user.getByText('该类团队的默认套餐').waitFor()
      await user.getByRole('button', { name: '发起申请' }).click()
      const dialog = user.getByRole('dialog')
      await expect(dialog.getByLabel('有效期')).toHaveCount(0)
      await dialog.getByLabel('额度数量').fill('100')
      await dialog.getByLabel('理由').fill('课程下周开始')
      await dialog.getByRole('button', { name: '提交申请' }).click()
      await user.getByText('申请已提交给计费管理员。').waitFor()
      await user
        .getByRole('row', { name: /100 额度/ })
        .getByText('待审批')
        .waitFor()
    })

    await test.step('the administrator approves, and the team has them', async () => {
      await operator.goto('/billing?tab=requests')
      const row = operator.getByRole('row', { name: new RegExp(team.name) })
      await row.getByRole('button', { name: '批准' }).click()
      const dialog = operator.getByRole('dialog')
      await dialog.getByLabel('备注').fill('祝顺利')
      await dialog.getByRole('button', { name: '批准' }).click()
      await operator.getByText('已批准，申请的资源已生效。').waitFor()
      expect((await owner.client.get(`/v1/teams/${team.id}`)).credit.balance).toBeGreaterThanOrEqual(100)
      await user.reload()
      await user
        .getByRole('row', { name: /100 额度/ })
        .getByText('已批准')
        .waitFor()
    })
  },
)
