// What a workspace may not do to the control plane, and what changing the
// worker's settings may not do to a running workspace.
import { baseURL } from '../lib/environment'
import { expect, sleep, test, unique } from '../lib/fixtures'
import { inWorkspace, kubectl, kubectlWorkspaces } from '../lib/kube'
import { coder } from '../lib/templates'

test('a workspace reaches the control plane only through the ingress', async ({ platform, admin }) => {
  const template = await platform.template(coder(`Control plane ${unique()}`))
  const local = await platform.worker('local')
  const ws = await platform.workspace(admin, { name: `cp-${unique()}`, template_id: template.id, worker_id: local.id })
  await platform.running(admin, ws.id)

  await test.step('neither the API servers nor Valkey answer it directly', async () => {
    const api = inWorkspace(
      ws.id,
      'curl',
      '-s',
      '-o',
      '/dev/null',
      '-m',
      '3',
      'http://idekube-apiserver.idekube:8080/healthz',
    )
    expect(api.status, 'curl exit status: 28 is a timeout').toBe(28)
    const valkey = inWorkspace(
      ws.id,
      'bash',
      '-c',
      'timeout 3 bash -c "</dev/tcp/idekube-valkey.idekube/6379" && echo open || echo closed',
    )
    expect(valkey.stdout.trim()).toBe('closed')
  })

  await test.step('through the ingress, as any client', async () => {
    const through = inWorkspace(
      ws.id,
      'curl',
      '-sk',
      '-o',
      '/dev/null',
      '-w',
      '%{http_code}',
      '-m',
      '5',
      `${baseURL()}/healthz`,
    )
    expect(through.stdout).toBe('200')
  })

  await test.step('Valkey wants its password', async () => {
    const out = kubectl(
      'exec',
      'idekube-valkey-0',
      '--',
      'sh',
      '-c',
      'REDISCLI_AUTH= valkey-cli ping 2>&1; valkey-cli ping',
    )
    expect(out).toMatch(/NOAUTH/)
    expect(out).toMatch(/PONG/)
  })

  await test.step('changing the worker’s settings restarts no running workspace', async () => {
    const uid = () =>
      kubectlWorkspaces('get', 'pod', '-l', `idekube.io/workspace=${ws.id}`, '-o', 'jsonpath={.items[0].metadata.uid}')
    const before = uid()
    const worker = (await admin.get('/v1/settings')).find((s: { name: string }) => s.name === 'worker').value
    await platform.settings('worker', { cpu_request_percent: worker.cpu_request_percent === 20 ? 30 : 20 })
    // Agents apply what changed within a reconcile, which runs every minute.
    await sleep(75_000)
    expect(uid()).toBe(before)
    expect((await admin.get(`/v1/workspaces/${ws.id}`)).phase).toBe('running')
  })
})
