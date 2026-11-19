// What the specs see of the cluster, through kubectl.
import { spawnSync } from 'node:child_process'
import { context, kubectl, namespace } from './environment'

export { kubectl }

// pod is the name of a workspace's pod.
export const pod = (workspace: string) =>
  kubectl('get', 'pod', '-l', `idekube.io/workspace=${workspace}`, '-o', 'jsonpath={.items[0].metadata.name}').trim()

export const podIP = (workspace: string) =>
  kubectl('get', 'pod', '-l', `idekube.io/workspace=${workspace}`, '-o', 'jsonpath={.items[0].status.podIP}').trim()

// inWorkspace runs a command in a workspace's container.
export function inWorkspace(workspace: string, ...command: string[]) {
  return spawnSync(
    'kubectl',
    ['--context', context, '-n', namespace, 'exec', pod(workspace), '-c', 'workspace', '--', ...command],
    { encoding: 'utf8' },
  )
}

// fromPod runs a command in a throwaway pod of the namespace, as any other
// pod of the cluster would.
export function fromPod(...command: string[]) {
  const name = `e2e-probe-${Date.now() % 100000}`
  return spawnSync(
    'kubectl',
    [
      '--context',
      context,
      '-n',
      namespace,
      'run',
      name,
      '--rm',
      '-i',
      '--restart=Never',
      '--image=curlimages/curl:8.11.1',
      '--quiet',
      '--',
      ...command,
    ],
    { encoding: 'utf8', timeout: 120_000 },
  )
}

// reach tells how a curl from a workspace to address:port ends: open,
// refused (let through to a closed port) or blocked (dropped on the way).
export function reach(workspace: string, address: string, port: number) {
  const r = inWorkspace(workspace, 'curl', '-s', '-o', '/dev/null', '-m', '3', `http://${address}:${port}/`)
  return ({ 0: 'open', 7: 'refused', 28: 'blocked' } as Record<number, string>)[r.status ?? -1] ?? `exit ${r.status}`
}
