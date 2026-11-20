// Where the suite runs: the `make minikube.up` installation unless the
// environment names another. Nothing about a particular installation is
// written here; it is read from the cluster.
import { execFileSync } from 'node:child_process'

export const context = process.env.KUBE_CONTEXT ?? 'idekube'
export const namespace = process.env.KUBE_NAMESPACE ?? 'idekube'

// Workspaces run apart from the platform, in a namespace of their own.
export const workspacesNamespace = process.env.KUBE_WORKSPACES_NAMESPACE ?? 'idekube-workspaces'

export function kubectl(...args: string[]): string {
  return execFileSync('kubectl', ['--context', context, '-n', namespace, ...args], { encoding: 'utf8' })
}

// kubectlWorkspaces is kubectl in the namespace workspaces run in.
export function kubectlWorkspaces(...args: string[]): string {
  return execFileSync('kubectl', ['--context', context, '-n', workspacesNamespace, ...args], { encoding: 'utf8' })
}

function fromCluster(): { baseURL: string; adminPassword: string } {
  const host = kubectl('get', 'ingress', 'idekube', '-o', 'jsonpath={.spec.rules[0].host}').trim()
  const tls = kubectl('get', 'ingress', 'idekube', '-o', 'jsonpath={.spec.tls[0].secretName}').trim()
  const password = kubectl('get', 'secret', 'idekube', '-o', 'jsonpath={.data.admin-password}').trim()
  return { baseURL: `${tls ? 'https' : 'http'}://${host}`, adminPassword: Buffer.from(password, 'base64').toString() }
}

let found: { baseURL: string; adminPassword: string } | undefined
function cluster() {
  found ??= fromCluster()
  return found
}

export const baseURL = (): string => process.env.BASE_URL ?? cluster().baseURL
export const adminPassword = (): string => process.env.ADMIN_PASSWORD ?? cluster().adminPassword

// The second worker the @workers specs place workspaces on, and where its
// agent runs: by default the `idekube-plain` minikube profile, whose network
// enforces no policy.
export const second = {
  worker: process.env.E2E_SECOND_WORKER ?? 'plain',
  context: process.env.E2E_SECOND_CONTEXT ?? 'idekube-plain',
  namespace: process.env.E2E_SECOND_NAMESPACE ?? 'idekube',
  agent: process.env.E2E_SECOND_AGENT ?? 'plain-agent',
}

export function kubectlOn(target: { context: string; namespace: string }, ...args: string[]): string {
  return execFileSync('kubectl', ['--context', target.context, '-n', target.namespace, ...args], { encoding: 'utf8' })
}
