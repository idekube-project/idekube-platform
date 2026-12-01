// What the documentation's screenshots are taken with. A shot is a test named
// by the image's path under docs/docs, which the page showing it links to; it
// passes when the image shows what the installation shows, and rewrites it
// when it no longer does. It is taken in every language a page that shows it
// is translated to, at the same path in that language's tree.
//
// The pictures show the accounts of accounts.yaml and what the scene makes,
// under the same names every run, so that a page that did not change is the
// same picture. What differs from one run or installation to the next, its
// hosts, the version it was built as and every time shown, is written as one
// value instead: a time that ticks reflows a table and would change it all.
// The installation's brand is left out, so that they show IDEKube as it ships.
import type { Locator, Page, PageAssertionsToHaveScreenshotOptions, Route } from '@playwright/test'
import { shown } from '../../docs/scripts/pictures.mjs'
import { account } from './accounts.ts'
import { baseURL } from './environment'
import { Client, expect, test as base, type Json, Platform, until } from './fixtures'
import { coder } from './templates'

export { expect }

// Scene makes what the pictures show, once per run, and removes it at the
// end. Something of the same name left by a run that was stopped is taken
// over and removed with the rest.
export class Scene {
  private readonly made = new Map<string, Promise<unknown>>()

  constructor(private readonly platform: Platform) {}

  private once<T>(key: string, make: () => Promise<T>): Promise<T> {
    if (!this.made.has(key)) this.made.set(key, make())
    return this.made.get(key) as Promise<T>
  }

  client(username: string): Promise<Client> {
    return this.once(`client:${username}`, async () => {
      const client = await Client.signIn(username, account(username).password)
      this.platform.later(() => client.dispose())
      return client
    })
  }

  // team is the shared team of accounts.yaml of that name.
  team(name: string): Promise<Json> {
    return this.once(`team:${name}`, async () => {
      const { items } = await this.platform.admin.get(
        `/v1/teams?all=true&kind=shared&q=${encodeURIComponent(name)}&limit=100`,
      )
      const found = items.find((t: Json) => t.name === name)
      expect(found, `team ${name} of accounts.yaml`).toBeTruthy()
      return found
    })
  }

  // template is a published template everyone may use.
  template(): Promise<Json> {
    return this.once('template', async () => {
      const source = coder('Python', 'description: Python and VS Code in the browser.\ntags: [python]')
      await this.adopt('/v1/templates?scope=all&q=Python&limit=100', 'Python', (t) => `/v1/templates/${t.id}`)
      return this.platform.template(source)
    })
  }

  // workspace is a workspace of username's in team, running unless told
  // otherwise.
  workspace(username: string, team: string, name: string, running = true): Promise<Json> {
    return this.once(`workspace:${team}:${name}`, async () => {
      const client = await this.client(username)
      const { id: team_id } = await this.team(team)
      await this.adopt(`/v1/workspaces?all=true&team_id=${team_id}&q=${name}`, name, (w) => `/v1/workspaces/${w.id}`)
      const { id: template_id } = await this.template()
      const ws = await this.platform.workspace(client, { name, template_id, team_id, start: running })
      return running ? this.platform.running(client, ws.id) : ws
    })
  }

  // volume is a volume of username's in team.
  volume(username: string, team: string, name: string, size_mb = 1024): Promise<Json> {
    return this.once(`volume:${team}:${name}`, async () => {
      const client = await this.client(username)
      const { id: team_id } = await this.team(team)
      await this.adopt(`/v1/volumes?all=true&team_id=${team_id}&q=${name}`, name, (v) => `/v1/volumes/${v.id}`)
      const volume = await client.post('/v1/volumes', { name, size_mb, team_id }, 201)
      this.platform.later(() => this.gone(`/v1/volumes/${volume.id}`))
      return volume
    })
  }

  // adopt removes what an earlier run left under that name.
  private async adopt(list: string, name: string, path: (found: Json) => string) {
    const { items } = await this.platform.admin.get(list)
    for (const found of items.filter((i: Json) => i.name === name)) await this.gone(path(found))
  }

  private async gone(path: string) {
    await this.platform.admin.call('DELETE', path)
    await until(`${path} gone`, async () => {
      const r = await this.platform.admin.api.get(path, { headers: this.platform.admin.headers })
      return r.status() === 404
    })
  }
}

type Fixtures = {
  // as is a page signed in as username, working in team when one is named,
  // in the language of the project.
  as: (username: string, team?: string) => Promise<Page>
}

export const test = base.extend<Fixtures, { scene: Scene }>({
  scene: [
    async ({ adminClient, browser }, use) => {
      const platform = new Platform(adminClient, browser)
      await use(new Scene(platform))
      await platform.close()
    },
    { scope: 'worker' },
  ],
  as: async ({ platform, scene }, use, info) => {
    await use(async (username, team) => {
      // What was unread when the picture was last taken is not what is now.
      await (await scene.client(username)).post('/v1/notifications/read', { all: true })
      const chosen = team ? (await scene.team(team)).id : ''
      const page = await platform.page(username, account(username).password, {
        storageState: {
          cookies: [],
          origins: [
            {
              origin: baseURL(),
              localStorage: [
                { name: 'idekube.team', value: chosen },
                { name: 'idekube.locale', value: info.project.name },
              ],
            },
          ],
        },
      })
      await page.context().route((url) => url.pathname === '/v1/meta', unbranded)
      await page.reload()
      return page
    })
  },
})

// unbranded answers what /v1/meta answers with every field of the branding
// plugin's empty, as when nothing is set: the default colours and logo.
async function unbranded(route: Route) {
  const response = await route.fetch()
  const meta = await response.json()
  if (meta.branding) meta.branding = Object.fromEntries(Object.keys(meta.branding).map((key) => [key, '']))
  await route.fulfill({ response, json: meta })
}

// shot declares the picture at path under docs/docs: take brings the page to
// what it shows and returns the page or the part of it to take.
export function shot(
  path: string,
  take: (fixtures: Fixtures & { scene: Scene }) => Promise<Page | Locator>,
  options: PageAssertionsToHaveScreenshotOptions = {},
) {
  test(path, async ({ as, scene, admin }, info) => {
    const locale = info.project.name
    test.skip(locale !== 'en' && !shown(locale).has(path), `no page in ${locale} shows it`)
    const target = await take({ as, scene })
    const page = 'goto' in target ? target : target.page()
    // A page that renders again renders the same times, and keeps what
    // generic wrote instead of them.
    await page.clock.setFixedTime(new Date())
    await generic(page, [...(await variable(admin)), ...(await times(page))])
    await expect(target).toHaveScreenshot(path.split('/'), options)
  })
}

type Swap = { pattern: string; flags: string; to: string }

const escape = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')

// variable is what differs between installations, and what it is written as.
async function variable(admin: Client): Promise<Swap[]> {
  const workers: Json[] = await admin.get('/v1/workers')
  const hosts = [
    { from: new URL(baseURL()).host, to: 'idekube.example.com' },
    ...workers
      .filter((w) => w.domain)
      .map((w) => ({ from: w.domain, to: w.name === 'local' ? 'ws.example.com' : `ws-${w.name}.example.com` })),
  ]
  return [
    ...hosts.map(({ from, to }) => ({ pattern: escape(from), flags: 'g', to })),
    { pattern: '\\bdev-\\d+(-[0-9a-f]+(-dirty)?)?\\b', flags: 'g', to: 'dev' },
  ]
}

// times is every time the page shows, as the UI writes them in its language
// (frontend/src/lib/format.ts) in UTC, and what it is written as: 5 minutes
// ago or from now, and 9 AM of January 15, 2026.
function times(page: Page): Promise<Swap[]> {
  return page.evaluate(() => {
    const lang = document.documentElement.lang
    const escape = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&').replace(/\s/g, '\\s')
    const either = (patterns: string[]) => `(${[...new Set(patterns)].join('|')})`
    const relative = new Intl.RelativeTimeFormat(lang, { numeric: 'auto', style: 'short' })
    const units = ['day', 'hour', 'minute', 'second'] as const
    const ago = (sign: number) =>
      either(
        units.flatMap((unit) =>
          [2, 5, 11, 21].map((n) =>
            relative
              .formatToParts(sign * n, unit)
              .map((part) => (part.type === 'integer' ? '\\d+' : escape(part.value)))
              .join(''),
          ),
        ),
      )
    const date = new Intl.DateTimeFormat(lang, { dateStyle: 'medium', timeStyle: 'medium' })
    const sample = new Date(Date.UTC(2026, 0, 15, 9))
    // A part named by words, a month or AM and PM, is any of its words; one
    // of digits is any number.
    const words: Record<string, Date[]> = {
      month: [...Array(12).keys()].map((month) => new Date(Date.UTC(2026, month, 15, 9))),
      dayPeriod: [sample, new Date(Date.UTC(2026, 0, 15, 21))],
    }
    const when = date
      .formatToParts(sample)
      .map(({ type, value }) =>
        type === 'literal'
          ? escape(value)
          : words[type]
            ? either(words[type].map((d) => escape(date.formatToParts(d).find((p) => p.type === type)!.value)))
            : '\\d+',
      )
      .join('')
    return [
      { pattern: ago(-1), flags: 'g', to: relative.format(-5, 'minute') },
      { pattern: ago(1), flags: 'g', to: relative.format(5, 'minute') },
      { pattern: when, flags: 'g', to: date.format(sample) },
    ]
  })
}

// generic writes what names the installation in the page's text and fields
// as what any installation could be.
async function generic(page: Page, swaps: Swap[]) {
  await page.evaluate((swaps) => {
    const swap = (text: string) =>
      swaps.reduce((t, { pattern, flags, to }) => t.replace(new RegExp(pattern, flags), to), text)
    const texts = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT)
    for (let node = texts.nextNode(); node; node = texts.nextNode()) {
      const now = swap(node.nodeValue ?? '')
      if (now !== node.nodeValue) node.nodeValue = now
    }
    for (const field of document.querySelectorAll<HTMLInputElement | HTMLTextAreaElement>('input, textarea')) {
      const now = swap(field.value)
      if (now !== field.value) field.value = now
    }
  }, swaps)
}
