// The development services of `make minikube.services`, reached through a
// port-forward for as long as a test needs them.
import { execFileSync, spawn } from 'node:child_process'
import { randomBytes } from 'node:crypto'
import { request, type APIRequestContext } from '@playwright/test'
import { context } from './environment'
import { sleep, unique, type Platform } from './fixtures'

const kubectlIn = (...args: string[]) =>
  execFileSync('kubectl', ['--context', context, '-n', 'idekube-dev', ...args], { encoding: 'utf8' })

async function forward(platform: Platform, service: string, port: number, local: number): Promise<APIRequestContext> {
  const process = spawn(
    'kubectl',
    ['--context', context, '-n', 'idekube-dev', 'port-forward', `svc/${service}`, `${local}:${port}`],
    {
      stdio: 'ignore',
    },
  )
  platform.later(async () => process.kill())
  await sleep(2000)
  const api = await request.newContext({ baseURL: `http://127.0.0.1:${local}` })
  platform.later(() => api.dispose())
  return api
}

type Mail = { ID: string; Subject: string }

// mailpit reads what reached the development mail server.
export async function mailpit(platform: Platform) {
  const api = await forward(platform, 'mailpit', 8025, 18025)
  return {
    to: async (address: string): Promise<Mail[]> =>
      (await (await api.get(`/api/v1/search?query=${encodeURIComponent(`to:${address}`)}`)).json()).messages ?? [],
    read: async (id: string) => (await api.get(`/api/v1/message/${id}`)).json(),
  }
}

// forge is a development forge, Gitea or Forgejo, which answers the same API
// and command line: a user of its own with a private repository and an
// OAuth application that sends people back to callback.
export async function forge(platform: Platform, name: 'gitea' | 'forgejo', callback: string) {
  const host = kubectlIn('get', 'ingress', name, '-o', 'jsonpath={.spec.rules[0].host}').trim()
  const url = `http://${host}`
  kubectlIn('rollout', 'status', `deploy/${name}`, '--timeout=180s')
  const username = `dev${unique()}`
  const password = `pw-${randomBytes(6).toString('hex')}`
  kubectlIn(
    'exec',
    `deploy/${name}`,
    '--',
    'gitea',
    'admin',
    'user',
    'create',
    '--username',
    username,
    '--password',
    password,
    '--email',
    `${username}@example.test`,
    '--must-change-password=false',
  )
  platform.later(async () =>
    kubectlIn('exec', `deploy/${name}`, '--', 'gitea', 'admin', 'user', 'delete', '--username', username, '--purge'),
  )
  const api = await request.newContext({
    baseURL: url,
    extraHTTPHeaders: { Authorization: `Basic ${Buffer.from(`${username}:${password}`).toString('base64')}` },
  })
  platform.later(() => api.dispose())
  const repository = await api.post('/api/v1/user/repos', {
    data: { name: 'starter', private: true, auto_init: true, default_branch: 'main' },
  })
  if (!repository.ok()) throw new Error(`repository: ${repository.status()} ${await repository.text()}`)
  const app = await (
    await api.post('/api/v1/user/applications/oauth2', {
      data: { name: `idekube-${username}`, redirect_uris: [callback], confidential_client: true },
    })
  ).json()
  return {
    url,
    host,
    username,
    password,
    api,
    clientID: app.client_id as string,
    clientSecret: app.client_secret as string,
  }
}
