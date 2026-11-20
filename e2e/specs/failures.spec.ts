// What survives a control-plane replica and an agent going away. It kills
// pods and containers of the installation, through minikube's node.
import { execFileSync } from 'node:child_process'
import { context } from '../lib/environment'
import { expect, sleep, test, unique, until } from '../lib/fixtures'
import { kubectl, kubectlWorkspaces } from '../lib/kube'
import { coder } from '../lib/templates'

const node = (...args: string[]) =>
  execFileSync('minikube', ['-p', context, 'ssh', '--', ...args], { encoding: 'utf8' })
// The worker runs two agents; the steps restart one of them.
const agentLog = () =>
  kubectl('logs', '-l', 'app.kubernetes.io/component=agent', '-c', 'agent', '--since=90s', '--tail=-1')
const agentPod = () =>
  kubectl('get', 'pod', '-l', 'app.kubernetes.io/component=agent', '-o', 'jsonpath={.items[0].metadata.name}').trim()
const agentContainer = (pod: string) => node('docker', 'ps', '-q', '--filter', `name=k8s_agent_${pod}`).trim()

test('workspaces outlive the replicas and agents that serve them @failures', async ({ platform, browser }) => {
  const ivy = await platform.user('ivy')
  const template = await platform.template(coder(`Survive ${unique()}`, '', '{cpu: 1, memory: 2Gi, storage: 1Gi}'))
  const ws = await platform.workspace(ivy.client, { name: 'survive', template_id: template.id })
  const phase = async () => (await ivy.client.get(`/v1/workspaces/${ws.id}`)).phase
  await platform.running(ivy.client, ws.id)
  const page = await (await browser.newContext()).newPage()
  const closed: string[] = []
  page.on('websocket', (socket) => socket.on('close', () => closed.push(socket.url())))
  const open = async () => {
    await page.goto((await ivy.client.post(`/v1/workspaces/${ws.id}/session`, { path: '/coder/' })).url)
    await page.waitForSelector('.monaco-workbench', { timeout: 90_000 })
    await sleep(5000)
    closed.length = 0
  }
  await open()

  await test.step('losing a control-plane replica keeps the editor and the reconciler going', async () => {
    // The replica that holds the agent's link.
    const holder = ['idekube-apiserver-0', 'idekube-apiserver-1'].find((pod) => {
      const events = kubectl('logs', pod, '-c', 'apiserver')
        .split('\n')
        .filter((l) => /"agent (dis)?connected".*"worker":"local"/.test(l))
      return /"agent connected"/.test(events.at(-1) ?? '')
    })
    expect(holder, 'a replica that holds the link').toBeTruthy()
    kubectl('delete', 'pod', holder!, '--wait=false')
    await until('the agent linked again', () => /connected to the control plane/.test(agentLog()), 90)
    await sleep(5000)
    expect(closed, 'what the editor lost').toEqual([])
    await until(
      'the replica back',
      () => kubectl('get', 'pod', holder!, '-o', 'jsonpath={.status.containerStatuses[0].ready}') === 'true',
    )
    await ivy.client.post(`/v1/workspaces/${ws.id}/stop`)
    await until('stopped', async () => (await phase()) === 'stopped')
    await ivy.client.post(`/v1/workspaces/${ws.id}/start`)
    await platform.running(ivy.client, ws.id)
    await open()
  })

  await test.step('an agent that restarts leaves the gateway serving', async () => {
    const pod = agentPod()
    const restarts = () =>
      Number(kubectl('get', 'pod', pod, '-o', 'jsonpath={.status.containerStatuses[?(@.name=="agent")].restartCount}'))
    const before = restarts()
    node('docker', 'kill', agentContainer(pod))
    await until('it restarted', () => restarts() > before && /connected to the control plane/.test(agentLog()))
    await sleep(5000)
    expect(closed, 'what the editor lost').toEqual([])
    const gateway = kubectl(
      'get',
      'pod',
      pod,
      '-o',
      'jsonpath={.status.containerStatuses[?(@.name=="gateway")].restartCount}',
    )
    expect(gateway).toBe('0')
    expect((await page.reload())?.status()).toBe(200)
    await page.waitForSelector('.monaco-workbench', { timeout: 60_000 })
  })

  await test.step('a command a lost link cut short is finished, once', async () => {
    await ivy.client.post(`/v1/workspaces/${ws.id}/stop`)
    await until('stopped', async () => (await phase()) === 'stopped')
    await ivy.client.post(`/v1/workspaces/${ws.id}/start`)
    for (const pod of kubectl('get', 'pod', '-l', 'app.kubernetes.io/component=agent', '-o', 'name')
      .trim()
      .split('\n')) {
      node('docker', 'kill', agentContainer(pod.replace('pod/', '')))
    }
    await platform.running(ivy.client, ws.id)
    const names = (kind: string) =>
      kubectlWorkspaces('get', kind, '-l', `idekube.io/workspace=${ws.id}`, '-o', 'name')
        .trim()
        .split('\n')
        .filter(Boolean)
    expect(names('statefulset')).toHaveLength(1)
    expect(names('pod')).toHaveLength(1)
  })
  await page.context().close()
})
