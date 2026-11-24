// The test accounts of accounts.yaml, and what makes the platform hold
// them. It runs before every e2e run and by itself (`make minikube.accounts`),
// so it is plain enough for Node to run as it is: no Playwright, no syntax
// beyond types.
import { readFileSync } from 'node:fs'
import { parse } from 'yaml'
import { adminPassword, baseURL } from './environment.ts'

export type Account = {
  username: string
  password: string
  display_name: string
  email: string
  roles: string[]
}
export type Team = {
  name: string
  description: string
  owner: string
  members: Record<string, 'admin' | 'member' | 'viewer'>
}
export type Person = { login: string; password: string; name: string; account?: string }
export type Course = {
  code: string
  name: string
  teachers: string[]
  students: string[]
  files: Record<string, string>
}
export type Accounts = {
  idekube: { bootstrap: string; users: Account[]; teams: Team[] }
  canvas: { admins: Person[]; teachers: Person[]; students: Person[]; courses: Course[] }
}

export const accounts: Accounts = parse(readFileSync(new URL('../accounts.yaml', import.meta.url), 'utf8'))

// account is the platform account of that username.
export function account(username: string): Account {
  const found = accounts.idekube.users.find((a) => a.username === username)
  if (!found) throw new Error(`accounts.yaml has no account ${username}`)
  return found
}

// administrator is who the suite acts as, and makes the others with.
export const administrator: Account = (() => {
  const found = accounts.idekube.users.find((a) => a.roles.includes('super_admin'))
  if (!found) throw new Error('accounts.yaml has no account with super_admin')
  return found
})()

// person is the Canvas person of that login.
export function person(login: string): Person {
  const { admins, teachers, students } = accounts.canvas
  const found = [...admins, ...teachers, ...students].find((p) => p.login === login)
  if (!found) throw new Error(`accounts.yaml has no Canvas person ${login}`)
  return found
}

// signIn is an access token of the account, or nothing when its password is
// not that.
async function signIn(username: string, password: string): Promise<string | undefined> {
  const r = await fetch(`${baseURL()}/v1/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username, password }),
  })
  if (r.status === 401) return undefined
  if (!r.ok) throw new Error(`signing in as ${username}: ${r.status} ${await r.text()}`)
  return (await r.json()).tokens?.access_token
}

// eslint-disable-next-line @typescript-eslint/no-explicit-any
async function call(token: string, method: string, path: string, body?: unknown): Promise<any> {
  const r = await fetch(`${baseURL()}${path}`, {
    method,
    headers: { Authorization: `Bearer ${token}`, ...(body !== undefined && { 'Content-Type': 'application/json' }) },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  const text = await r.text()
  if (!r.ok) throw new Error(`${method} ${path}: ${r.status} ${text}`)
  return text ? JSON.parse(text) : undefined
}

// operator is a token to make accounts with: the administrator's, or, until
// there is one, the bootstrap administrator's or the API token ADMIN_TOKEN.
// The bootstrap administrator is asked only then, as one with a second
// factor does not sign in with its password alone and counts each attempt.
async function operator(): Promise<string> {
  const { bootstrap } = accounts.idekube
  const token =
    process.env.ADMIN_TOKEN ??
    (await signIn(administrator.username, administrator.password)) ??
    (await signIn(bootstrap, adminPassword()))
  if (!token) {
    throw new Error(
      `neither ${administrator.username} nor ${bootstrap} signs in with a password alone: ` +
        `set ADMIN_TOKEN to an API token of an administrator to make ${administrator.username}`,
    )
  }
  return token
}

// seed makes the platform hold the accounts and teams of accounts.yaml,
// correcting what differs; it changes a password only when it no longer
// signs in, so that the sessions of those trying the platform by hand last.
export async function seed(): Promise<void> {
  const { users, teams } = accounts.idekube
  const admin = await operator()
  for (const a of users) {
    const fields = { email: a.email, display_name: a.display_name, roles: a.roles }
    const found = (await call(admin, 'GET', `/v1/users?q=${encodeURIComponent(a.username)}&limit=100`)).items.find(
      (u: { username: string }) => u.username === a.username,
    )
    if (!found) {
      await call(admin, 'POST', '/v1/users', { username: a.username, password: a.password, ...fields })
      continue
    }
    // Only what differs: no one may change their own roles, even to the same.
    const differs = Object.fromEntries(
      Object.entries({ ...fields, status: 'active' }).filter(
        ([key, value]) =>
          JSON.stringify(key === 'roles' ? [...found.roles].sort() : found[key]) !==
          JSON.stringify(key === 'roles' ? [...a.roles].sort() : value),
      ),
    )
    if (Object.keys(differs).length) await call(admin, 'PATCH', `/v1/users/${found.id}`, differs)
    if (!(await signIn(a.username, a.password))) {
      await call(admin, 'PATCH', `/v1/users/${found.id}`, { password: a.password })
    }
  }
  for (const t of teams) {
    let team = (
      await call(admin, 'GET', `/v1/teams?all=true&kind=shared&q=${encodeURIComponent(t.name)}&limit=100`)
    ).items.find((found: { name: string }) => found.name === t.name)
    if (!team) {
      const owner = await signIn(t.owner, account(t.owner).password)
      if (!owner) throw new Error(`${t.owner} does not sign in to make ${t.name}`)
      team = await call(owner, 'POST', '/v1/teams', { name: t.name, description: t.description })
    } else if (team.description !== t.description) {
      await call(admin, 'PATCH', `/v1/teams/${team.id}`, { description: t.description })
    }
    const members: { user_id: string; username: string; role: string }[] = await call(
      admin,
      'GET',
      `/v1/teams/${team.id}/members`,
    )
    const wanted: Record<string, string> = { [t.owner]: 'owner', ...t.members }
    for (const [username, role] of Object.entries(wanted)) {
      const member = members.find((m) => m.username === username)
      if (!member) await call(admin, 'POST', `/v1/teams/${team.id}/members`, { username, role })
      else if (member.role !== role) {
        await call(admin, 'PATCH', `/v1/teams/${team.id}/members/${member.user_id}`, { role })
      }
    }
  }
}

if (import.meta.main) {
  await seed()
  console.log(`${baseURL()} holds the accounts of accounts.yaml`)
}
