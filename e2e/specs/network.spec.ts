// The network on a cluster that enforces NetworkPolicy (Calico): isolated,
// workspaces stop reaching each other, a workspace lets one of its team in
// from its drawer, the platform's rules go first, and without isolation it
// is all lifted. Reachability is tried from inside the pods.
import { spawnSync } from 'node:child_process'
import { administrator } from '../lib/accounts.ts'
import { expect, test, unique, until, type Json } from '../lib/fixtures'
import { inWorkspace, kubectlWorkspaces, podIP, reach } from '../lib/kube'
import { becomes, egressTarget, rule, running } from '../lib/network'
import { coder } from '../lib/templates'

test('workspaces exchange what the network rules let through', { tag: ['@network'] }, async ({ platform, admin }) => {
  await platform.settings('network', { isolation: false, rules: [] })
  const alice = await platform.user('net-alice')
  const bob = await platform.user('net-bob')
  const template = await platform.template(coder(`Net ${unique()}`))
  const web = await running(platform, alice, template, 'web')
  const client = await running(platform, alice, template, 'client')
  const outsider = await running(platform, bob, template, 'outsider')
  const target = egressTarget()
  const policies = () =>
    JSON.parse(kubectlWorkspaces('get', 'networkpolicy', '-l', 'app.kubernetes.io/managed-by=idekube', '-o', 'json'))
      .items as { metadata?: { name?: string }; spec?: { policyTypes?: string[] } }[]
  const isolatedPolicies = () => policies().filter((p) => p.spec?.policyTypes?.includes('Egress'))
  const operator = await platform.page(administrator.username, administrator.password)
  const page = await platform.page(alice.username, alice.password)
  const drawer = () => page.locator('section', { has: page.getByRole('heading', { name: 'Network' }) })

  await test.step('without isolation, workspaces reach each other except on sidecar ports', async () => {
    expect([
      reach(outsider, podIP(web), 80),
      reach(client, podIP(web), 80),
      reach(web, target.ip, target.port),
      reach(outsider, podIP(web), 7070),
      reach(outsider, podIP(web), 7071),
    ]).toEqual(['open', 'open', 'open', 'blocked', 'blocked'])
  })

  await test.step('isolated, a workspace is reached by its worker alone', async () => {
    await operator.goto('/network')
    await operator.getByRole('switch', { name: 'Keep workspaces apart' }).click()
    await operator.getByRole('alertdialog').getByRole('button', { name: 'Turn on isolation' }).click()
    await until('the isolation policies', () => isolatedPolicies().length >= 3 || isolatedPolicies().length, 60)
    await becomes('the outsider kept out', outsider, podIP(web), 80, 'blocked')
    await becomes('the team kept out', client, podIP(web), 80, 'blocked')
    // The worker still serves it, and it still resolves names and reaches out.
    const { url } = await alice.client.post(`/v1/workspaces/${web}/session`, { path: '/' })
    const served = spawnSync('curl', ['-s', '-o', '/dev/null', '-w', '%{http_code}', '-m', '10', url], {
      encoding: 'utf8',
    }).stdout
    expect(['200', '302']).toContain(served)
    expect(inWorkspace(web, 'getent', 'hosts', 'kubernetes.default.svc.cluster.local').status).toBe(0)
    expect(reach(web, target.ip, target.port)).toBe('open')
  })

  await test.step('a workspace lets one of its team in from its drawer', async () => {
    await page.goto(`/workspaces?ws=${web}`)
    await drawer().getByText('No other workspace can reach it.').waitFor()
    await drawer().getByRole('combobox', { name: 'Peer' }).click()
    await page.getByRole('option', { name: 'client' }).click()
    await drawer().getByRole('textbox', { name: 'Ports' }).fill('80')
    await drawer().getByRole('button', { name: 'Allow' }).click()
    await drawer().getByText('client · TCP 80').waitFor()
    await becomes('the client let in', client, podIP(web), 80, 'open')
    expect([reach(client, podIP(web), 8080), reach(outsider, podIP(web), 80)]).toEqual(['blocked', 'blocked'])
  })

  await test.step('the platform’s rules go before a workspace’s', async () => {
    await operator.goto('/network')
    await operator.getByText('No rules').waitFor()
    await rule(operator, {
      direction: 'Reaching the workspace',
      action: 'Deny',
      peer: 'Every workspace',
      protocol: 'TCP',
      ports: '80',
    })
    await operator.getByRole('button', { name: 'Save' }).click()
    await operator.getByText('Rules saved').first().waitFor()
    await becomes('the client kept out again', client, podIP(web), 80, 'blocked')
  })

  await test.step('an exception moved before a denied address takes effect', async () => {
    await rule(operator, { direction: 'Reached from the workspace', action: 'Deny', peer: target.ip })
    await operator.getByRole('button', { name: 'Save' }).click()
    await becomes('target denied', web, target.ip, target.port, 'blocked')
    await rule(operator, {
      direction: 'Reached from the workspace',
      action: 'Allow',
      peer: `${target.ip}/32`,
      ports: String(target.port),
    })
    await operator.getByRole('button', { name: 'Move up' }).nth(2).click()
    await operator.getByRole('button', { name: 'Save' }).click()
    await becomes('target allowed on its port', web, target.ip, target.port, 'open')
    const rules = (await alice.client.get(`/v1/workspaces/${web}/network`)).platform
    expect(rules.map((r: Json) => r.action)).toEqual(['deny', 'allow', 'deny'])
    await page.goto(`/workspaces?ws=${web}`)
    await page.getByText('It reaches anything but as these say:').waitFor()
  })

  await test.step('without isolation, workspaces are unrestricted again except on sidecar ports', async () => {
    await admin.patch('/v1/settings/network', { isolation: false })
    await until('the isolation policies lifted', () => isolatedPolicies().length === 0 || isolatedPolicies().length, 90)
    expect(policies().map((p) => p.metadata?.name)).toEqual([
      expect.stringMatching(/^idekube-sidecar-guard-[a-f0-9]{16}$/),
    ])
    await becomes('the outsider back in', outsider, podIP(web), 80, 'open')
    expect([
      reach(web, target.ip, target.port),
      reach(outsider, podIP(web), 7070),
      reach(outsider, podIP(web), 7071),
    ]).toEqual(['open', 'blocked', 'blocked'])
  })
})
