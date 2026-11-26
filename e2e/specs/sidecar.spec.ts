// The sidecar next to every workspace: variables, tasks and SSH keys reach a
// running workspace without restarting it.
import { expect, test, unique, until } from '../lib/fixtures'
import { kubectlWorkspaces } from '../lib/kube'
import { newKey, ssh, type Key } from '../lib/ssh'
import { coder } from '../lib/templates'

test('what a person changes reaches their running workspace', { tag: ['@workspaces'] }, async ({ platform }) => {
  const fay = await platform.user('fay')
  const first = newKey('first')
  const second = newKey('second')
  await fay.client.confirm()
  const added = await fay.client.post('/v1/users/me/ssh-keys', { name: 'first', public_key: first.public }, 201)
  const value = 'hello "world" 50% $HOME'
  await fay.client.put('/v1/users/me/variables/E2E_VAR', { value })
  const template = await platform.template(
    coder(
      `Sidecar ${unique()}`,
      `  - {name: SSH, path: /ssh, protocol: ssh}
tasks:
  - name: hello
    init: echo init-ran >> ~/init.txt
    command: echo "task sees $E2E_VAR" > ~/task.txt
`,
      '{cpu: 1, memory: 2Gi, storage: 2Gi}',
    ),
  )
  const ws = await platform.workspace(fay.client, { name: 'side', template_id: template.id })
  const run = (key: Key, command: string) => ssh(ws, key, command).stdout.trim()

  await test.step('it runs with its sidecar, and nothing else in the cluster', async () => {
    await platform.running(fay.client, ws.id)
    const pod = JSON.parse(kubectlWorkspaces('get', 'pod', '-l', `idekube.io/workspace=${ws.id}`, '-o', 'json'))
      .items[0]
    expect(pod.spec.initContainers[0]).toMatchObject({ name: 'idekube', restartPolicy: 'Always' })
    const sidecarMounts = (pod.spec.initContainers[0].volumeMounts ?? []) as {
      name: string
      mountPath: string
      readOnly?: boolean
    }[]
    expect(sidecarMounts).toContainEqual(
      expect.objectContaining({ name: 'idekube-tls', mountPath: '/etc/idekube/tls', readOnly: true }),
    )
    const workspaceMounts = (pod.spec.containers[0].volumeMounts ?? []) as { name: string; mountPath: string }[]
    expect(workspaceMounts.some((m) => m.name === 'idekube-tls' || m.mountPath === '/etc/idekube/tls')).toBe(false)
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

  await test.step('a shell sees the variables verbatim', async () => {
    expect(run(first, 'echo "$E2E_VAR"')).toBe(value)
  })

  await test.step('so do the services supervisord started', async () => {
    const environ = run(
      first,
      `tr '\\0' '\\n' < /proc/$(pgrep -u idekube -f code-server | head -1)/environ | grep ^E2E_VAR= || true`,
    )
    expect(environ).toBe(`E2E_VAR=${value}`)
  })

  await test.step('the template’s tasks ran as the user', async () => {
    await until('the task’s output', () => run(first, 'cat ~/task.txt 2>/dev/null').startsWith('task sees hello'), 30)
    expect(run(first, 'cat ~/init.txt')).toBe('init-ran')
  })

  await test.step('a variable of the workspace overrides the person’s', async () => {
    await fay.client.put(`/v1/workspaces/${ws.id}/variables/E2E_VAR`, { value: 'override' })
    await until('the new value in a new shell', () => run(first, 'echo "$E2E_VAR"') === 'override', 30)
  })

  await test.step('a key added to the profile works at once; a deleted one stops', async () => {
    await fay.client.confirm()
    await fay.client.post('/v1/users/me/ssh-keys', { name: 'second', public_key: second.public }, 201)
    await until('signing in with the new key', () => run(second, 'whoami') === 'idekube', 30)
    await fay.client.delete(`/v1/users/me/ssh-keys/${added.id}`, 204)
    await until('the old key refused', () => ssh(ws, first, 'true').status !== 0, 30)
  })

  await test.step('root is not signed into with the user’s keys', async () => {
    expect(ssh(ws, second, 'true', 'root').status).not.toBe(0)
  })

  await test.step('the pod never restarted', async () => {
    const pod = JSON.parse(kubectlWorkspaces('get', 'pod', '-l', `idekube.io/workspace=${ws.id}`, '-o', 'json'))
      .items[0]
    expect(pod.status.containerStatuses.reduce((n: number, c: { restartCount: number }) => n + c.restartCount, 0)).toBe(
      0,
    )
  })
})
