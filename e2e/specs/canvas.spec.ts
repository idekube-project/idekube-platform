// This spec needs a disposable Canvas installation and a fresh seeded course.
// The IDEKube platform can also hold registrations for other LMS installations.
import { execFileSync } from 'node:child_process'
import { readFileSync } from 'node:fs'
import type { BrowserContext, Page } from '@playwright/test'
import { account, accounts, administrator, person } from '../lib/accounts.ts'
import { baseURL, context, namespace } from '../lib/environment'
import { expect, sleep, test, unique, until, type Json } from '../lib/fixtures'
import { inWorkspace, kubectl } from '../lib/kube'
import { coder } from '../lib/templates'

const psql = (query: string) =>
  kubectl('exec', 'sts/idekube-postgresql', '--', 'psql', '-U', 'idekube', '-tAc', query).trim()

test(
  'a teacher places course files that a student’s workspace receives',
  { tag: ['@plugins', '@extended', '@canvas'] },
  async ({ platform, admin }) => {
    const canvasNamespace = process.env.CANVAS_NAMESPACE
    if (!canvasNamespace || canvasNamespace === 'idekube-dev' || canvasNamespace === namespace) {
      throw new Error('Set CANVAS_NAMESPACE to the namespace of a disposable Canvas installation')
    }
    const host = execFileSync(
      'kubectl',
      ['--context', context, '-n', canvasNamespace, 'get', 'ingress', 'canvas', '-o', 'jsonpath={.spec.rules[0].host}'],
      { encoding: 'utf8' },
    ).trim()
    const canvas = process.env.CANVAS_URL ?? `https://${host}`
    expect(canvas).toBe(`https://${host}`)
    if (!process.env.CANVAS_SEED)
      throw new Error('Set CANVAS_SEED to the seed file of the disposable Canvas installation')
    const seed = JSON.parse(readFileSync(process.env.CANVAS_SEED, 'utf8'))
    const course = accounts.canvas.courses[0]!
    const courseID = seed.courses[course.code]
    const [canvasAdmin, teacher, student] = [
      accounts.canvas.admins[0]!,
      person(course.teachers[0]!),
      person(course.students[0]!),
    ]
    expect(String(courseID)).toMatch(/^\d+$/)
    if (!(await admin.get('/v1/plugins')).find((p: Json) => p.name === 'canvas')?.enabled) {
      await platform.plugin('canvas', true)
    }
    const existing: Json[] = await admin.get('/v1/canvas/platforms')
    const before = new Set(existing.map((p) => p.id))
    if (existing.some((p) => p.base_url && new URL(p.base_url).origin === canvas)) {
      throw new Error('Use an unregistered, disposable Canvas installation for this test')
    }
    const settings = (await admin.get('/v1/settings')).find((s: Json) => s.name === 'canvas')
    if (!settings.value.allow_private_networks) await platform.settings('canvas', { allow_private_networks: true })
    let platformID = ''
    let clientID = ''
    const name = `Canvas lab ${unique()}`
    const template = await platform.template(coder(name))
    const inCanvas = async (login: string, password: string): Promise<{ context: BrowserContext; page: Page }> => {
      const context = await platform.context({ locale: 'en-US' })
      const page = await context.newPage()
      page.on('pageerror', (e) => platform.problems.push(`pageerror ${page.url().slice(0, 60)}: ${e.message}`))
      await page.goto(`${canvas}/login/canvas`)
      await page.locator('#pseudonym_session_unique_id').fill(login)
      await page.locator('#pseudonym_session_password').fill(password)
      await page.locator('input[type=submit], button[type=submit]').first().click()
      await page.waitForLoadState('networkidle')
      return { context, page }
    }
    // connectAs signs in to IDEKube on page, which a launch brought there, and
    // connects who the LMS says they are to that account.
    const connectAs = async (page: Page, username: string) => {
      await page.waitForURL((url) => url.pathname === '/login')
      await page.getByLabel('Username').fill(username)
      await page.getByLabel('Password').fill(account(username).password)
      await page.keyboard.press('Enter')
      await page.waitForURL(/\/lti\/launches\//)
      await page.getByRole('button', { name: 'Connect and continue' }).click()
    }
    const owner = await inCanvas(canvasAdmin.login, canvasAdmin.password)
    const ours = platform.watch(await owner.context.newPage())
    const registration = () =>
      ours.getByRole('row').filter({
        has: ours.getByText(`${canvas} · ${clientID}`, { exact: true }),
      })

    await test.step('an administrator registers the platform from Canvas', async () => {
      await ours.goto('/login')
      await ours.getByLabel('Username').fill(administrator.username)
      await ours.getByLabel('Password').fill(administrator.password)
      await ours.keyboard.press('Enter')
      await ours.waitForURL((url) => url.pathname === '/')
      await ours.goto('/canvas')
      await ours.getByRole('button', { name: 'Register with an LMS' }).first().click()
      const dialog = ours.getByRole('dialog')
      await dialog.getByText('/v1/canvas/register').first().waitFor()
      const link = (await dialog.locator('code, pre').first().innerText()).trim()
      expect(link.startsWith(`${baseURL()}/v1/canvas/register`)).toBe(true)
      await dialog.getByRole('button', { name: 'Close' }).first().click()
      await dialog.waitFor({ state: 'hidden' })

      const page = owner.page
      await page.goto(`${canvas}/accounts/1/developer_keys`)
      await page
        .getByRole('button', { name: /Developer Key/ })
        .first()
        .click()
      await page.getByRole('menuitem', { name: /LTI Registration/ }).click()
      const register = page.getByRole('dialog')
      const field = register.getByLabel('Dynamic Registration Url')
      await until(
        'the link taken',
        async () => {
          await field.fill(link)
          await sleep(500)
          return (await field.inputValue()) === link
        },
        15,
      )
      await register.getByRole('button', { name: 'Continue' }).click()
      await until(
        'the new Canvas registration',
        async () => {
          const added = (await admin.get('/v1/canvas/platforms')).filter(
            (p: Json) => !before.has(p.id) && p.base_url === canvas,
          )
          if (!added.length) return false
          expect(added).toHaveLength(1)
          platformID = added[0].id
          clientID = added[0].client_id
          return true
        },
        60,
      )
      expect(platformID).toMatch(/^[a-f0-9-]{36}$/)
      expect(clientID).toBeTruthy()
      platform.later(async () => {
        const registrations: Json[] = await admin.get('/v1/canvas/platforms')
        const own = registrations.find((p) => p.id === platformID && p.base_url === canvas && p.client_id === clientID)
        if (own && !before.has(own.id)) await admin.delete(`/v1/canvas/platforms/${own.id}`)
      })
      await register.getByText('Placements').first().waitFor()
      await register.getByRole('button', { name: 'Enable & Close' }).click()
      await register.waitFor({ state: 'detached' })
      // Canvas installs a dynamically registered app unavailable to courses.
      await page.goto(`${canvas}/accounts/1/apps/manage`)
      await page.getByRole('link', { name: 'IDEKube', exact: true }).click()
      await page.getByRole('button', { name: /Modify availability/ }).click()
      const availability = page.getByRole('dialog').last()
      await availability.getByRole('combobox').click()
      await page.getByRole('option', { name: 'Available', exact: true }).click()
      await availability.getByRole('button', { name: 'Save' }).click()
      await page.getByText('Available', { exact: true }).first().waitFor()

      await ours.reload()
      await expect(registration()).toBeVisible()
    })

    await test.step('the administrator gives it a developer key for files', async () => {
      await registration().getByRole('button', { name: 'Edit', exact: true }).click()
      const dialog = ours.getByRole('dialog')
      await dialog.getByLabel('Developer key for files (client id)').fill(seed.api_client_id)
      await dialog.getByLabel('Its secret').fill(seed.api_client_secret)
      await dialog.getByRole('button', { name: 'Save' }).click()
      await registration().getByText('Teachers pick them').waitFor()
      const saved: Json[] = await admin.get('/v1/canvas/platforms')
      expect(saved.find((p) => p.id === platformID)?.api_client_id).toBe(seed.api_client_id)
      expect(saved.filter((p) => before.has(p.id))).toEqual(existing)
    })

    const teamName = `Course team ${unique()}`
    const sharedTeam = await admin.post('/v1/teams', { name: teamName })
    platform.later(async () => {
      await admin.delete(`/v1/teams/${sharedTeam.id}`)
    })
    await admin.post(`/v1/teams/${sharedTeam.id}/members`, {
      username: teacher.account!,
      role: 'owner',
    })

    await test.step('a teacher binds a shared team and places an activity with course files in a module', async () => {
      const { context, page } = await inCanvas(teacher.login, teacher.password)
      await page.goto(`${canvas}/courses/${courseID}/modules`)
      await page.waitForLoadState('networkidle')
      const modules = page.locator('.context_module:not(#context_module_blank)')
      await expect(modules, 'Publish All requires an empty, disposable course').toHaveCount(0)
      await page.getByRole('button', { name: 'Create a new Module' }).first().click()
      await page.getByLabel('Module Name').fill('Week 1')
      await page.getByRole('button', { name: 'Add Module' }).click()
      await modules.filter({ hasText: 'Week 1' }).locator('.add_module_item_link').click()
      const adding = page.getByRole('dialog').last()
      await adding.locator('select').first().selectOption({ label: 'External Tool' })
      await adding.getByText('IDEKube', { exact: true }).click()
      let frame = page.frames().find((f) => f.url().startsWith(`${baseURL()}/lti/deep-link/`))
      await until(
        'the picker',
        () => !!(frame = page.frames().find((f) => f.url().startsWith(`${baseURL()}/lti/deep-link/`))),
        30,
      )
      await frame!.getByText('Place an IDEKube activity').waitFor()
      // The picker acts as the teacher's account once they connected it, in
      // a window of IDEKube's own.
      const [connecting] = await Promise.all([
        context.waitForEvent('page'),
        frame!.getByRole('button', { name: 'Connect an IDEKube account' }).click(),
      ])
      platform.watch(connecting)
      await Promise.all([connecting.waitForEvent('close'), connectAs(connecting, teacher.account!)])
      await frame!.getByLabel('Title').fill('Lab 1')
      await frame!.getByLabel('Course team').click()
      await frame!.getByRole('option', { name: teamName }).click()
      await frame!.getByLabel('Template').click()
      await frame!.getByRole('option', { name }).click()
      const [popup] = await Promise.all([
        context.waitForEvent('page'),
        frame!.getByRole('button', { name: 'Allow access to course files' }).click(),
      ])
      await popup.waitForLoadState()
      await Promise.all([popup.waitForEvent('close'), popup.getByRole('button', { name: /Authorize/ }).click()])
      await frame!.getByText('labs/lab1.py').waitFor()
      await frame!.getByText('2 files chosen').waitFor()
      await frame!.getByRole('button', { name: 'Add to the course' }).click()
      await until(
        'the item filled in',
        () =>
          adding
            .locator('input')
            .evaluateAll((inputs) => inputs.some((i) => (i as HTMLInputElement).value === 'Lab 1')),
        30,
      )
      await Promise.all([
        page.waitForResponse(
          (r) =>
            r.request().method() === 'POST' &&
            /\/courses\/\d+\/modules\/\d+\/items$/.test(new URL(r.url()).pathname) &&
            r.ok(),
        ),
        adding.getByRole('button', { name: 'Add Item' }).click(),
      ])
      await page.locator('.ig-title', { hasText: 'Lab 1' }).first().waitFor()
      // Wait for Canvas to finish binding the new module item's Backbone model before Publish All.
      await page.waitForLoadState('networkidle')
      // Students see only what is published.
      await page.getByRole('button', { name: /Publish All/ }).click()
      const all = page.getByRole('menuitem', { name: /Publish all modules and items/ })
      if (await all.count()) await all.click()
      const go = page.getByRole('dialog').getByRole('button', { name: /Continue|Publish/ })
      if (await go.count()) await go.last().click()
      await sleep(4000)
    })

    let ws = ''
    await test.step('a student opens the activity and starts a workspace', async () => {
      const { context, page } = await inCanvas(student.login, student.password)
      await page.goto(`${canvas}/courses/${courseID}/modules`)
      await page.locator('.ig-title', { hasText: 'Lab 1' }).first().click()
      await page.waitForLoadState('networkidle')
      const [tab] = await Promise.all([
        context.waitForEvent('page'),
        page
          .getByRole('button', { name: /new window|new tab/i })
          .or(page.getByRole('link', { name: /new window|new tab/i }))
          .first()
          .click(),
      ])
      platform.watch(tab)
      await connectAs(tab, student.account!)
      await tab.waitForURL(/\/lti\/activities\//)
      await tab.getByRole('heading', { name: 'Lab 1' }).waitFor()
      await tab.getByText('2 files').waitFor({ timeout: 60_000 })
      await tab.getByRole('button', { name: 'Start my workspace' }).click()
      const open = tab.getByRole('button', { name: 'Open workspace' })
      await open.waitFor()
      await until('running', () => open.isEnabled(), 240)
      const activity = new URL(tab.url()).pathname.split('/').filter(Boolean).at(-1)
      expect(activity).toMatch(/^[a-f0-9-]{36}$/)
      ws = psql(`select w.workspace_id from canvas_workspaces w
        join canvas_activities a on a.id = w.activity_id
        where a.id = '${activity}' and a.platform_id = '${platformID}' and a.template_id = '${template.id}'`)
      expect(ws).toMatch(/^[a-z0-9-]+$/)
      platform.later(async () => {
        await admin.delete(`/v1/workspaces/${ws}`)
        await until('gone', async () => (await admin.raw('GET', `/v1/workspaces/${ws}`)).status() === 404)
      })
      await open.click()
      await tab.waitForURL(/\/workspaces\/.+\/open/)
    })

    await test.step('the workspace has the course files under the course and activity', async () => {
      await until(
        'the files',
        () => inWorkspace(ws, 'cat', '/run/idekube-tasks/canvas.exit').stdout.trim() === '0',
        120,
      )
      expect(inWorkspace(ws, 'cat', '/home/idekube/introduction-to-programming/lab-1/labs/lab1.py').stdout).toContain(
        'hello from lab 1',
      )
      expect(
        inWorkspace(ws, 'stat', '-c', '%U', '/home/idekube/introduction-to-programming/lab-1/README.md').stdout.trim(),
      ).toBe('idekube')
    })

    await test.step('the course uses the bound team and adds the student who chose it', async () => {
      const team = psql(
        `select team_id from canvas_courses where platform_id = '${platformID}' and api_id = '${courseID}'`,
      )
      expect(team).toBe(sharedTeam.id)
      const members = psql(
        `select string_agg(u.username || ':' || m.role, ',' order by m.role) from team_members m join users u on u.id = m.user_id where m.team_id = '${team}'`,
      )
      expect(members).toMatch(/student[^,]*:member/)
      expect(members).toMatch(/teacher[^,]*:(owner|admin)/)
    })
  },
)
