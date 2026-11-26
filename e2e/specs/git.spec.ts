// The Git plugin against the development Gitea: a person connects through OAuth
// in the browser, a workspace clones a private repository and pushes to it with
// their credentials, which go once the plugin is off. The administrators' own
// hosts stay as they are.
import { chromium } from '@playwright/test'
import { administrator } from '../lib/accounts.ts'
import { baseURL } from '../lib/environment'
import { expect, test, unique, until, type Json } from '../lib/fixtures'
import { inWorkspace } from '../lib/kube'
import { forge as development } from '../lib/services'
import { coder } from '../lib/templates'

test(
  'a workspace works on a person’s private repository on Gitea with their credentials',
  { tag: ['@plugins', '@extended', '@services'] },
  async ({ platform }) => {
    const name = 'gitea'
    const title = 'Gitea (e2e)'
    const forge = await development(platform, name, `${baseURL()}/v1/git/callback`)
    await platform.plugin('git', true)
    const provider = `e2e-${name}`
    const before = (await platform.admin.get('/v1/settings')).find((s: Json) => s.name === 'git').value.providers
    await platform.settings('git', {
      allow_insecure_http: true,
      providers: [
        ...before.filter((p: Json) => p.name !== provider),
        {
          name: provider,
          kind: 'gitea',
          title,
          base_url: forge.url,
          client_id: forge.clientID,
          client_secret: forge.clientSecret,
        },
      ],
    })
    await test.step('administrators see the host and the callback to register', async () => {
      const admin = await platform.page(administrator.username, administrator.password, { locale: 'en-US' })
      await admin.goto('/git')
      await admin.getByText(`${baseURL()}/v1/git/callback`).waitFor()
      await admin
        .getByRole('row', { name: new RegExp(title.replace(/[()]/g, '\\$&')) })
        .getByText(forge.url)
        .waitFor()
    })
    const gia = await platform.user('gia')
    const template = await platform.template(coder(`Git ${unique()}`))
    // The forge is plain HTTP, which Chrome's HTTPS-First mode would stop at an interstitial.
    const browser = await chromium.launch({
      channel: 'chrome',
      args: [
        '--disable-features=HttpsFirstBalancedModeAutoEnable,HttpsUpgrades,HttpsFirstModeV2ForTypicallySecureUsers',
      ],
    })
    platform.later(() => browser.close())
    const page = await (await browser.newContext({ baseURL: baseURL(), locale: 'en-US' })).newPage()
    page.on('pageerror', (e) => platform.problems.push(`pageerror: ${e.message}`))
    await page.goto('/login')
    await page.getByLabel('Username').fill(gia.username)
    await page.getByLabel('Password').fill(gia.password)
    await page.keyboard.press('Enter')
    await page.waitForURL((url) => url.pathname === '/')
    const repository = `${forge.url}/${forge.username}/starter.git`

    await test.step(`an account is connected through ${title}’s OAuth`, async () => {
      await page.goto('/profile?tab=git')
      await page.getByRole('button', { name: `Connect ${title}` }).click()
      await page.waitForURL((url) => url.host === forge.host)
      await page.locator('input[name=user_name]').fill(forge.username)
      await page.locator('input[name=password]').fill(forge.password)
      await page
        .locator('form')
        .getByRole('button', { name: /Sign In/i })
        .click()
      await page.getByRole('button', { name: /Authorize Application/i }).click()
      await page.waitForURL('**/profile?tab=git')
      await page.getByText(`Your ${title} account is connected.`).first().waitFor()
      await page.getByText(`Connected as ${forge.username}`).waitFor()
    })

    let ws: Json
    await test.step('the form picks a private repository and the workspace clones it', async () => {
      await page.goto(`/workspaces/new?template=${template.id}`)
      await page.getByLabel('Name', { exact: true }).fill('repo')
      const section = page.locator('section', { hasText: 'Repositories' })
      await section.getByPlaceholder('Find a repository').fill('star')
      await section.getByRole('button', { name: new RegExp(`${forge.username}/starter`) }).click()
      await section.getByLabel('Repository URL').first().waitFor()
      await platform.onLocal(page)
      await page.getByRole('button', { name: 'Create workspace' }).click()
      await until(
        'the workspace',
        async () => !!(ws = (await gia.client.get('/v1/workspaces')).items.find((w: Json) => w.name === 'repo')),
        30,
      )
      platform.later(async () => {
        await platform.admin.delete(`/v1/workspaces/${ws.id}`)
        await until(
          'gone',
          async () =>
            (await platform.admin.api.get(`/v1/workspaces/${ws.id}`, { headers: platform.admin.headers })).status() ===
            404,
        )
      })
      expect(ws.extensions.git?.repositories?.[0]?.url).toBe(repository)
      await platform.running(gia.client, ws.id)
      await until(
        'the clone',
        () => inWorkspace(ws.id, 'cat', '/run/idekube-tasks/git-starter.exit').stdout.trim() === '0',
        90,
      )
      expect(inWorkspace(ws.id, 'cat', '/home/idekube/starter/README.md').stdout).toContain('starter')
    })

    await test.step('git pushes with the person’s credentials', async () => {
      const pushed = inWorkspace(
        ws.id,
        'su',
        '-',
        'idekube',
        '-c',
        'cd ~/starter && git config user.email ws@example.test && git config user.name ws && echo pushed > from-workspace.txt ' +
          '&& git add . && git commit -qm "from the workspace" && git push -q origin main',
      )
      expect(pushed.status, pushed.stderr).toBe(0)
      expect((await forge.api.get(`/api/v1/repos/${forge.username}/starter/contents/from-workspace.txt`)).ok()).toBe(
        true,
      )
    })

    await test.step('the drawer lists the repository and the tasks show the clone', async () => {
      await page.goto(`/workspaces?ws=${ws.id}`)
      const drawer = page.getByRole('dialog')
      await drawer.getByText(repository).waitFor()
      await drawer.getByText('git-starter').waitFor()
    })

    await test.step('credentials live only in sidecar memory over Unix socket and are scoped per repository', async () => {
      // No plaintext credentials file may exist on disk.
      expect(inWorkspace(ws.id, 'test', '!', '-e', '/run/idekube/git/credentials').status).toBe(0)
      expect(inWorkspace(ws.id, 'test', '-S', '/run/idekube/git.sock').status).toBe(0)
      // An unattached repository on the same host receives no credentials.
      const unattached = inWorkspace(
        ws.id,
        'su',
        '-',
        'idekube',
        '-c',
        `printf 'protocol=http\\nhost=${forge.host}\\npath=${forge.username}/unattached.git\\n\\n' | /usr/local/bin/idekube-git-credential get`,
      )
      expect(unattached.status).toBe(0)
      expect(unattached.stdout.trim()).toBe('')
    })

    await test.step('turned off, the workspace loses the credentials at once', async () => {
      await platform.admin.put('/v1/plugins/git', { enabled: false })
      await until(
        'no credentials',
        () =>
          inWorkspace(
            ws.id,
            'su',
            '-',
            'idekube',
            '-c',
            `printf 'protocol=http\\nhost=${forge.host}\\npath=${forge.username}/starter.git\\n\\n' | /usr/local/bin/idekube-git-credential get`,
          ).stdout.trim() === '',
        30,
      )
      expect((await gia.client.get(`/v1/workspaces/${ws.id}`)).extensions.git).toBeUndefined()
    })
  },
)
