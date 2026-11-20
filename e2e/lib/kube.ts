// What the specs see of the cluster, through kubectl.
import { spawnSync } from 'node:child_process'
import { context, kubectl, kubectlWorkspaces, workspacesNamespace } from './environment'

export { kubectl, kubectlWorkspaces }

// pod is the name of a workspace's pod.
export const pod = (workspace: string) =>
  kubectlWorkspaces(
    'get',
    'pod',
    '-l',
    `idekube.io/workspace=${workspace}`,
    '-o',
    'jsonpath={.items[0].metadata.name}',
  ).trim()

export const podIP = (workspace: string) =>
  kubectlWorkspaces(
    'get',
    'pod',
    '-l',
    `idekube.io/workspace=${workspace}`,
    '-o',
    'jsonpath={.items[0].status.podIP}',
  ).trim()

// inWorkspace runs a command in a workspace's container.
export function inWorkspace(workspace: string, ...command: string[]) {
  return spawnSync(
    'kubectl',
    ['--context', context, '-n', workspacesNamespace, 'exec', pod(workspace), '-c', 'workspace', '--', ...command],
    { encoding: 'utf8' },
  )
}

// fromPod runs a command in a throwaway pod beside the workspaces, as any other
// pod of the cluster would, and gives what it printed once it ended. The
// output is read from the pod's log: an attached run may miss what the
// container printed before attaching.
export function fromPod(...command: string[]) {
  const name = `e2e-probe-${Date.now() % 100000}`
  const on = ['--context', context, '-n', workspacesNamespace]
  const run = spawnSync(
    'kubectl',
    [...on, 'run', name, '--restart=Never', '--image=curlimages/curl:8.11.1', '--command', '--', ...command],
    { encoding: 'utf8' },
  )
  if (run.status !== 0) return run
  try {
    for (let waited = 0; waited < 120; waited++) {
      const phase = kubectlWorkspaces('get', 'pod', name, '-o', 'jsonpath={.status.phase}').trim()
      if (phase === 'Succeeded' || phase === 'Failed') {
        const logs = spawnSync('kubectl', [...on, 'logs', name], { encoding: 'utf8' })
        return { ...logs, status: phase === 'Succeeded' ? 0 : 1 }
      }
      Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, 1000)
    }
    return { ...run, status: 1, stderr: `${name} did not end within two minutes` }
  } finally {
    spawnSync('kubectl', [...on, 'delete', 'pod', name, '--wait=false'], { encoding: 'utf8' })
  }
}

// reach tells how a curl from a workspace to address:port ends: open,
// refused (let through to a closed port) or blocked (dropped on the way).
export function reach(workspace: string, address: string, port: number) {
  const r = inWorkspace(workspace, 'curl', '-s', '-o', '/dev/null', '-m', '3', `http://${address}:${port}/`)
  return ({ 0: 'open', 7: 'refused', 28: 'blocked' } as Record<number, string>)[r.status ?? -1] ?? `exit ${r.status}`
}
