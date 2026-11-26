// What a workspace may not do to the control plane: direct access to the API
// servers and Valkey is blocked, ingress stays reachable, and Valkey requires
// authentication.
import { baseURL, namespace } from '../lib/environment'
import { expect, test, unique } from '../lib/fixtures'
import { inWorkspace, kubectl } from '../lib/kube'
import { coder } from '../lib/templates'

test(
  'a workspace reaches the control plane only through the ingress',
  { tag: ['@core'] },
  async ({ platform, admin }) => {
    const template = await platform.template(coder(`Control plane ${unique()}`))
    const local = await platform.worker('local')
    const ws = await platform.workspace(admin, {
      name: `cp-${unique()}`,
      template_id: template.id,
      worker_id: local.id,
    })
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
        `http://idekube-apiserver.${namespace}:8080/healthz`,
      )
      expect(api.status, 'curl exit status: 28 is a timeout').toBe(28)
      const valkey = inWorkspace(
        ws.id,
        'bash',
        '-c',
        `timeout 3 bash -c "</dev/tcp/idekube-valkey.${namespace}/6379" && echo open || echo closed`,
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
  },
)
