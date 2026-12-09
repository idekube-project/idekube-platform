// The fixtures every spec builds on. Whatever a test creates through them,
// users, templates, workspaces, settings and plugin switches, is undone when
// the test ends, whether it passed or not.
import {
  test as base,
  expect,
  request,
  type APIRequestContext,
  type APIResponse,
  type Browser,
  type BrowserContext,
  type BrowserContextOptions,
  type Page,
} from '@playwright/test'
import { administrator } from './accounts.ts'
import { baseURL } from './environment'

export { expect }

export type Json = any // eslint-disable-line @typescript-eslint/no-explicit-any

// Client calls the API as one account. Every call expects a success unless
// it says which status it wants. It signs in again once its token expires,
// as a long run outlasts one.
export class Client {
  private constructor(
    readonly api: APIRequestContext,
    private token: string,
    readonly username: string,
    private readonly password: string,
  ) {}

  static async signIn(username: string, password: string): Promise<Client> {
    const api = await request.newContext({ baseURL: baseURL() })
    const client = new Client(api, '', username, password)
    await client.renew()
    return client
  }

  private async renew() {
    const r = await this.api.post('/v1/auth/login', { data: { username: this.username, password: this.password } })
    expect(r.status(), `signing in as ${this.username}: ${await r.text()}`).toBe(200)
    this.token = (await r.json()).tokens.access_token
  }

  // Confirms who the account is again, as making another way in asks.
  async confirm() {
    await this.post('/v1/auth/confirm', { method: 'password', password: this.password })
  }

  get headers() {
    return { Authorization: `Bearer ${this.token}` }
  }

  async raw(method: string, path: string, data?: unknown): Promise<APIResponse> {
    let r = await this.api.fetch(path, { method, headers: this.headers, data })
    if (r.status() === 401 && (await r.text()).includes('"invalid_token"')) {
      await this.renew()
      r = await this.api.fetch(path, { method, headers: this.headers, data })
    }
    return r
  }

  async call(method: string, path: string, data?: unknown, status?: number): Promise<Json> {
    const r = await this.raw(method, path, data)
    if (status !== undefined) expect(r.status(), `${method} ${path}: ${await r.text()}`).toBe(status)
    else expect(r.ok(), `${method} ${path}: ${r.status()} ${await r.text()}`).toBe(true)
    const text = await r.text()
    return text ? JSON.parse(text) : undefined
  }

  get = (path: string, status?: number) => this.call('GET', path, undefined, status)
  post = (path: string, data?: unknown, status?: number) => this.call('POST', path, data, status)
  put = (path: string, data?: unknown, status?: number) => this.call('PUT', path, data, status)
  patch = (path: string, data?: unknown, status?: number) => this.call('PATCH', path, data, status)
  delete = (path: string, status?: number) => this.call('DELETE', path, undefined, status)
  dispose = () => this.api.dispose()
}

export const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms))

// until polls ok every second until it returns true or the deadline passes,
// failing with what it returned last otherwise.
export async function until(what: string, ok: () => Promise<unknown> | unknown, seconds = 120): Promise<void> {
  let last: unknown
  const deadline = Date.now() + seconds * 1000
  do {
    last = await ok()
    if (last === true) return
    await sleep(1000)
  } while (Date.now() < deadline)
  throw new Error(`timed out: ${what} (last ${JSON.stringify(last)})`)
}

// A number unlike any other test's, for names in shared places.
export const unique = () => `${Date.now() % 1_000_000}${Math.floor(Math.random() * 100)}`

export type User = { id: string; username: string; password: string; client: Client }

// Platform creates what a test needs and undoes it afterwards, last first.
export class Platform {
  private undo: (() => Promise<unknown>)[] = []
  private localWorker?: Json
  readonly problems: string[] = []

  constructor(
    readonly admin: Client,
    private readonly browser: Browser,
  ) {}

  later(step: () => Promise<unknown>) {
    this.undo.push(step)
  }

  async close() {
    const failures: unknown[] = []
    for (const step of this.undo.reverse()) {
      await step().catch((e) => failures.push(e))
    }
    if (failures.length) throw new Error(`cleaning up: ${failures.map(String).join('; ')}`)
  }

  async user(prefix = 'e2e', extra: Record<string, unknown> = {}): Promise<User> {
    const username = `${prefix}-${unique()}`
    const password = `${username}-password`
    const created = await this.admin.post('/v1/users', { username, password, ...extra }, 201)
    const client = await Client.signIn(username, password)
    this.later(async () => {
      await client.dispose()
      await this.admin.call('DELETE', `/v1/users/${created.id}`)
    })
    return { id: created.id, username, password, client }
  }

  // template publishes a template as the administrator: submitted, approved
  // and public unless told otherwise.
  async template(source: string, visibility: 'public' | 'private' = 'public'): Promise<Json> {
    const template = await this.admin.post('/v1/templates', { source }, 201)
    this.later(() => this.admin.delete(`/v1/templates/${template.id}`))
    await this.admin.post(`/v1/templates/${template.id}/revisions/1/submit`)
    await this.admin.post(`/v1/templates/${template.id}/revisions/1/approve`)
    if (visibility === 'public') await this.admin.patch(`/v1/templates/${template.id}`, { visibility })
    return template
  }

  // workspace creates a workspace as client, on the local worker unless body
  // names another; it is deleted, and gone, before what it was made from.
  async workspace(client: Client, body: Record<string, unknown>): Promise<Json> {
    const ws = await client.post('/v1/workspaces', { worker_id: (await this.local()).id, ...body }, 201)
    this.later(async () => {
      await this.admin.call('DELETE', `/v1/workspaces/${ws.id}`)
      await until(`workspace ${ws.id} gone`, async () => {
        const r = await this.admin.raw('GET', `/v1/workspaces/${ws.id}`)
        return r.status() === 404
      })
    })
    return ws
  }

  // running waits for a workspace to run, and fails as soon as it fails.
  async running(client: Client, id: string, seconds = 300): Promise<Json> {
    let now: Json
    await until(
      `workspace ${id} running`,
      async () => {
        now = await client.get(`/v1/workspaces/${id}`)
        if (now.phase === 'failed') throw new Error(`workspace failed: ${now.status_message}`)
        return now.phase === 'running' || now.phase
      },
      seconds,
    )
    return now
  }

  // local is the worker the suite looks into: what a test makes goes there
  // unless it says otherwise, as other workers may take workspaces too.
  async local(): Promise<Json> {
    this.localWorker ??= await this.worker('local')
    return this.localWorker
  }

  // onLocal has a form put what it makes on the local worker, when the form
  // offers a choice: it does whenever there is more than one worker, unless
  // the volumes it mounts decide, which must be local's then.
  async onLocal(page: Page) {
    if ((await this.admin.get('/v1/workers/locations')).length < 2) return
    const local = (await this.local()).title
    const field = page.getByRole('combobox', { name: /^(Worker|工作节点|Nœud)(\s|$)/ })
    if (await field.isDisabled()) {
      await expect(field).toContainText(local)
      return
    }
    await field.click()
    await page.getByRole('option', { name: local, exact: true }).click()
  }

  // worker is the worker of that name.
  async worker(name: string): Promise<Json> {
    const found = (await this.admin.get('/v1/workers')).find((w: Json) => w.name === name)
    expect(found, `worker ${name}`).toBeTruthy()
    return found
  }

  // uncordon lets workspaces onto a worker until the test ends.
  async uncordon(worker: Json) {
    await this.admin.patch(`/v1/workers/${worker.id}`, { state: 'active' })
    this.later(() => this.admin.patch(`/v1/workers/${worker.id}`, { state: worker.state }))
  }

  // plugin turns a plugin on or off until the test ends.
  async plugin(name: string, enabled: boolean) {
    const before = (await this.admin.get('/v1/plugins')).find((p: Json) => p.name === name).enabled
    await this.admin.put(`/v1/plugins/${name}`, { enabled })
    this.later(() => this.admin.put(`/v1/plugins/${name}`, { enabled: before }))
  }

  // settings changes fields of a settings section until the test ends.
  async settings(section: string, patch: Record<string, unknown>) {
    const before = (await this.admin.get('/v1/settings')).find((s: Json) => s.name === section).value
    await this.admin.patch(`/v1/settings/${section}`, patch)
    const restore = Object.fromEntries(Object.keys(patch).map((key) => [key, before[key] ?? null]))
    this.later(() => this.admin.patch(`/v1/settings/${section}`, restore))
  }

  // sharedVolumes offers a standard volume class and a shared one until the
  // test ends.
  async sharedVolumes() {
    await this.settings('worker', {
      volume_classes: [
        { name: 'standard', title: '标准盘', storage_class: '', expandable: true, shared: false },
        { name: 'shared', title: '共享盘', storage_class: '', expandable: true, shared: true },
      ],
    })
  }

  // context is a browser context of its own, closed when the test ends.
  async context(options: BrowserContextOptions = {}): Promise<BrowserContext> {
    const context = await this.browser.newContext(options)
    this.later(() => context.close())
    return context
  }

  // watch makes what page logs as errors problems the test fails on. What a
  // workspace's own pages log is its image's to answer for, not the
  // platform's: a workspace is where a page lands with a ticket.
  watch(page: Page): Page {
    const workspaces = new Set<string>()
    const origin = (url: string) => (URL.canParse(url) ? new URL(url).origin : '')
    const record = (url: string) => {
      if (URL.canParse(url) && new URL(url).searchParams.has('idekube_ticket')) {
        workspaces.add(origin(url))
      }
    }
    // The gateway strips ?idekube_ticket= via 302 before committing the document,
    // so watch both the initial navigation request and committed frame URLs.
    page.on('request', (request) => record(request.url()))
    page.on('framenavigated', (frame) => record(frame.url()))
    page.on('pageerror', (e) => {
      if (!workspaces.has(origin(page.url()))) this.problems.push(`pageerror: ${e.message}`)
    })
    page.on('console', (m) => {
      const from = origin(m.location().url) || origin(page.url())
      if (m.type() === 'error' && !/Failed to load resource/.test(m.text()) && !workspaces.has(from)) {
        this.problems.push(`console: ${m.text().slice(0, 300)}`)
      }
    })
    return page
  }

  // page is a watched browser signed in as username.
  async page(username: string, password: string, options: BrowserContextOptions = {}): Promise<Page> {
    const page = this.watch(await (await this.context(options)).newPage())
    await page.goto('/login')
    await page.getByLabel(/^(Username|用户名|Nom d’utilisateur)$/).fill(username)
    await page.getByLabel(/^(Password|密码|Mot de passe)$/).fill(password)
    await page.keyboard.press('Enter')
    await page.waitForURL((url) => url.pathname === '/')
    return page
  }
}

type Fixtures = { platform: Platform; admin: Client }
type WorkerFixtures = { adminClient: Client }

export const test = base.extend<Fixtures, WorkerFixtures>({
  adminClient: [
    async ({}, use) => {
      const client = await Client.signIn(administrator.username, administrator.password)
      await use(client)
      await client.dispose()
    },
    { scope: 'worker' },
  ],
  admin: async ({ adminClient }, use) => use(adminClient),
  platform: async ({ adminClient, browser }, use) => {
    const platform = new Platform(adminClient, browser)
    await use(platform)
    await platform.close()
    expect(platform.problems, 'what the pages logged').toEqual([])
  },
})
