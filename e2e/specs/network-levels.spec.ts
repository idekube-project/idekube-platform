// Workers tell whether their cluster enforces network policies (local runs
// Calico, the second worker a network that does not), and rules come in
// three levels: the platform's, each worker's, then each workspace's.
import { adminPassword } from '../lib/environment'
import { expect, test, unique, until } from '../lib/fixtures'
import { reach } from '../lib/kube'
import { becomes, mailpitIP, rule, running } from '../lib/network'
import { second } from '../lib/environment'
import { coder } from '../lib/templates'

test('rules come from the platform, the worker and the workspace, in that order @workers', async ({
  platform,
  admin,
}) => {
  const local = await platform.worker('local')
  const other = await platform.worker(second.worker)
  await platform.uncordon(other)
  await platform.plugin('network', true)
  await platform.settings('network', { rules: [] })
  for (const w of [local, other]) {
    const before = (await admin.get('/v1/network/workers')).find((x: { id: string }) => x.id === w.id)?.rules ?? []
    await admin.put(`/v1/network/workers/${w.id}`, { rules: [] })
    platform.later(() => admin.put(`/v1/network/workers/${w.id}`, { rules: before }))
  }
  const alice = await platform.user('lv-alice')
  const template = await platform.template(coder(`Levels ${unique()}`))
  const web = await running(platform, alice, template, 'web')
  const far = await running(platform, alice, template, 'far', second.worker)
  const mailpit = mailpitIP()
  const operator = await platform.page('admin', adminPassword())
  const page = await platform.page(alice.username, alice.password)
  const scopes = () => operator.getByRole('navigation', { name: 'Rules of' })

  await test.step('each worker tells whether its cluster enforces network policies', async () => {
    const state = async (id: string) => (await admin.get(`/v1/workers/${id}`)).inventory.network_policies?.state
    await until(
      'both checked',
      async () => {
        const got = [await state(local.id), await state(other.id)]
        return (got[0] === 'enforced' && got[1] === 'unenforced') || got.join('/')
      },
      180,
    )
    await operator.goto(`/workers/${local.id}`)
    await operator.getByText('Network policies', { exact: true }).waitFor()
    await operator.getByText('Enforced', { exact: true }).waitFor()
    await operator.goto(`/workers/${other.id}`)
    await operator.getByText('Not enforced', { exact: true }).waitFor()
  })

  await test.step('a worker’s rules apply to its workspaces', async () => {
    expect(reach(web, mailpit, 8025)).toBe('open')
    await operator.goto('/network')
    await scopes()
      .getByRole('button', { name: other.title || other.name })
      .click()
    await operator.getByText('Not enforced', { exact: true }).waitFor()
    await scopes()
      .getByRole('button', { name: local.title || local.name })
      .click()
    await operator.getByText('Enforced', { exact: true }).waitFor()
    await rule(operator, {
      direction: 'Reached from the workspace',
      action: 'Deny',
      peer: `${mailpit}/32`,
      note: 'the mail sink of this cluster',
    })
    await operator.getByRole('button', { name: 'Save' }).click()
    await operator.getByText('Rules saved').first().waitFor()
    await becomes('mailpit denied by the worker', web, mailpit, 8025, 'blocked')
    const kept = (await admin.get('/v1/network/workers')).find((w: { id: string }) => w.id === local.id).rules
    expect(kept).toMatchObject([{ note: 'the mail sink of this cluster' }])
  })

  await test.step('the platform’s rules go before the worker’s', async () => {
    await scopes().getByRole('button', { name: 'Platform' }).click()
    await operator.getByText('No rules').waitFor()
    await rule(operator, {
      direction: 'Reached from the workspace',
      action: 'Allow',
      peer: mailpit,
      protocol: 'TCP',
      ports: '8025',
    })
    await operator.getByRole('button', { name: 'Save' }).click()
    await becomes('mailpit allowed by the platform', web, mailpit, 8025, 'open')
  })

  await test.step('a workspace’s drawer shows the three levels, and a worker that does not enforce them', async () => {
    await page.goto(`/workspaces?ws=${web}`)
    const section = page.locator('section', { has: page.getByRole('heading', { name: 'Network' }) })
    await section.getByText('It reaches anything but as these say:').waitFor()
    const rows = await section.locator('li').allInnerTexts()
    expect(
      rows.some((r) => /platform/.test(r) && /8025/.test(r)),
      rows.join(' | '),
    ).toBe(true)
    expect(
      rows.some((r) => /worker/.test(r) && r.includes(mailpit)),
      rows.join(' | '),
    ).toBe(true)
    await expect(section.getByRole('note')).toHaveCount(0)
    await page.goto(`/workspaces?ws=${far}`)
    const elsewhere = page.locator('section', { has: page.getByRole('heading', { name: 'Network' }) })
    await elsewhere.getByRole('note').getByText('does not enforce network policies').waitFor()
  })
})
