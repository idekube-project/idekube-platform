// Billing in Chinese: an administrator makes a plan on the full-page editor
// (with a recurring cron credit grant) that shared teams have by default,
// a team asks for credits (without picking expiry), and the administrator
// approves with an expiry. Also tests temporary plan request approval.
import { administrator } from '../lib/accounts.ts'
import { expect, test, unique, type Json } from '../lib/fixtures'

test(
  'a team has the default plan, asks for credits and is given them',
  { tag: ['@teams', '@extended'] },
  async ({ platform, admin }) => {
    const plan = `Course ${unique()}`
    const proPlan = `Pro ${unique()}`
    const owner = await platform.user('pia')
    const operator = await platform.page(administrator.username, administrator.password, {
      locale: 'zh-CN',
    })
    const user = await platform.page(owner.username, owner.password, { locale: 'zh-CN' })
    platform.later(async () => {
      const all = await admin.get('/v1/plans')
      for (const name of [plan, proPlan]) {
        const made = all.find((p: Json) => p.name === name)
        if (made) await admin.delete(`/v1/plans/${made.id}`)
      }
    })

    await test.step('the administrator makes a plan for shared teams on the full-page editor', async () => {
      await operator.goto('/billing')
      await expect(operator.getByRole('tab', { name: '定时发放' })).toHaveCount(0)
      await operator.getByRole('link', { name: '新建套餐' }).first().click()
      await operator.waitForURL('**/billing/plans/new')
      await operator.getByLabel('名称').fill(plan)
      await operator.getByRole('combobox').first().click()
      await operator.getByRole('option', { name: '共享团队' }).click()
      await operator.getByRole('switch').first().click()
      await operator.getByLabel('工作空间').fill('20')
      await operator.getByRole('button', { name: '添加定时发放规则' }).click()
      await operator.getByLabel('名称').nth(1).fill('每月基础额度')
      await operator.getByLabel('额度数量').fill('50')
      await operator.getByRole('button', { name: '新建套餐' }).click()
      await operator.waitForURL('**/billing')
      const row = operator.getByRole('row', { name: new RegExp(plan) })
      await row.getByText('默认 · 共享').waitFor()
      await row.getByText(/每月基础额度/).waitFor()
    })

    const team = await owner.client.post('/v1/teams', { name: `Lab ${unique()}` }, 201)
    platform.later(() => admin.delete(`/v1/teams/${team.id}`))

    await test.step('a new shared team has it, sees its scheduled grant, and asks for credits without choosing expiry', async () => {
      await user.goto(`/teams/${team.id}?tab=quota`)
      await user.getByText(`套餐 ${plan}`).waitFor()
      await user.getByText('该类团队的默认套餐').waitFor()
      await user.getByText('每月基础额度').waitFor()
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

    await test.step('the administrator approves credits, and the team has them', async () => {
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

    await test.step('a temporary plan assignment overrides baseline and can be revoked', async () => {
      const createdPro = await admin.post(
        '/v1/plans',
        { name: proPlan, quota: { workspaces: 40, cpu_m: 16000, memory_mb: 32768, storage_mb: 102400 } },
        201,
      )
      await admin.put(`/v1/teams/${team.id}/plan`, {
        plan_id: createdPro.id,
        expires_in: '7d',
        note: '期末加速',
      })
      await operator.goto(`/teams/${team.id}?tab=quota`)
      await operator.getByText(`套餐 ${proPlan}`).waitFor()
      await operator.getByText(`到期后恢复为 ${plan}`).waitFor()
      await operator.getByRole('button', { name: '撤销临时套餐' }).click()
      await operator.getByRole('alertdialog').getByRole('button', { name: '撤销临时套餐' }).click()
      await operator.getByText('临时套餐已撤销。').waitFor()
      await operator.getByText(`套餐 ${plan}`).waitFor()
    })
  },
)
