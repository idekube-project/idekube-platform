// Workspaces behind their worker's gateway.
import { request } from '@playwright/test'
import { baseURL } from '../lib/environment'
import { expect, test, until, unique } from '../lib/fixtures'
import { fromPod, kubectlWorkspaces, podIP } from '../lib/kube'
import { coder } from '../lib/templates'

test('a workspace is served through its worker’s gateway alone', { tag: ['@workspaces'] }, async ({ platform }) => {
  // What holds where the network keeps nothing apart: a pod reaches the workspace's.
  await platform.settings('network', { isolation: false })
  const erin = await platform.user('erin')
  const template = await platform.template(
    coder(`Gateway ${unique()}`, '  - {name: SSH, path: /ssh, protocol: ssh}\n', '{cpu: 1, memory: 2Gi, storage: 2Gi}'),
  )
  const ws = await platform.workspace(erin.client, { name: 'gw', template_id: template.id })
  const origin = ws.url.replace(/\/$/, '')
  const raw = await request.newContext({ maxRedirects: 0 })
  platform.later(() => raw.dispose())

  await test.step('it is placed on the local worker and runs', async () => {
    expect(ws.worker.name).toBe('local')
    await platform.running(erin.client, ws.id)
  })

  await test.step('only a StatefulSet and sidecar TLS Secret stand for it in the cluster', async () => {
    const objects = kubectlWorkspaces(
      'get',
      'statefulset,deployment,service,ingress,secret',
      '-l',
      `idekube.io/workspace=${ws.id}`,
      '-o',
      'name',
    )
    expect(objects.trim().split('\n').sort()).toEqual([`secret/ws-${ws.id}-tls`, `statefulset.apps/ws-${ws.id}`])
  })

  await test.step('a visitor without a session is sent to sign in', async () => {
    const r = await raw.get(`${origin}/coder/?folder=/x`, { headers: { accept: 'text/html' } })
    expect(r.status()).toBe(302)
    expect(r.headers().location).toBe(
      `${baseURL()}/workspaces/${ws.id}/open?rd=${encodeURIComponent('/coder/?folder=/x')}`,
    )
    expect((await raw.get(`${origin}/coder/`)).status()).toBe(401)
  })

  await test.step('public paths are whole segments and survive no tricks', async () => {
    for (const path of ['/sshx', '/ssh/..%2Fcoder/', '/ssh/../coder/', '//ssh/../coder/', '/SSH/../coder/']) {
      const r = await raw.get(`${origin}${path}`, { headers: { accept: 'text/html' } })
      const location = r.headers().location ?? ''
      expect(r.status(), path).not.toBe(200)
      if (r.status() >= 300 && r.status() < 400) {
        expect(location, path).toMatch(/workspaces\/.*\/open|^\/coder\//)
        if (location.startsWith('/')) {
          // Envoy normalized the path; following it must ask for a session.
          const again = await raw.get(`${origin}${location}`, { headers: { accept: 'text/html' } })
          expect(again.status(), `${path} → ${location}`).toBe(302)
          expect(again.headers().location).toContain('/open?')
        }
      }
    }
  })

  const context = await platform.context()
  const page = await context.newPage()
  await test.step('the editor opens through the session ticket', async () => {
    const opened = await erin.client.post(`/v1/workspaces/${ws.id}/session`, { path: '/coder/' })
    await page.goto(opened.url)
    await page.waitForSelector('.monaco-workbench', { timeout: 60_000 })
    const session = (await context.cookies(origin)).find((c) => c.name === 'idekube_ws')
    expect(session?.httpOnly && session.secure).toBe(true)
  })

  await test.step('another pod cannot reach the workspace past the gateway', async () => {
    const ip = podIP(ws.id)
    const out = fromPod(
      'sh',
      '-c',
      `curl -s -o /dev/null -w '%{http_code} ' http://${ip}/coder/; ` +
        `curl -s -o /dev/null -w '%{http_code} ' -H 'x-idekube-container-access-token: guess' http://${ip}/coder/; ` +
        `curl -s -o /dev/null -w '%{http_code}' http://${ip}/health`,
    )
    expect(out.stdout.trim(), out.stderr).toBe('401 401 200')
  })

  await test.step('traffic through the gateway is activity', async () => {
    const before = (await erin.client.get(`/v1/workspaces/${ws.id}`)).last_active_at
    await until(
      'last_active_at moves',
      async () => {
        await page.keyboard.press('Control+Shift+P')
        await page.keyboard.type('>View: Toggle Terminal')
        await page.keyboard.press('Escape')
        return (await erin.client.get(`/v1/workspaces/${ws.id}`)).last_active_at > before
      },
      200,
    )
  })
  await context.close()

  await test.step('a stopped workspace sends visitors to the platform', async () => {
    await erin.client.post(`/v1/workspaces/${ws.id}/stop`)
    await until('stopped', async () => (await erin.client.get(`/v1/workspaces/${ws.id}`)).phase === 'stopped')
    await until('no longer routed', async () => {
      const r = await raw.get(`${origin}/coder/`, { headers: { accept: 'text/html', cookie: 'idekube_ws=x' } })
      return r.status() === 302 && r.headers().location!.startsWith(`${baseURL()}/workspaces/${ws.id}/open`)
    })
  })
})
