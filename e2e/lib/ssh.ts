// SSH into workspaces as people do: through the WebSocket tunnel of their
// SSH endpoint, carried by idk, with keys ssh-keygen made.
import { execFileSync, spawnSync } from 'node:child_process'
import { mkdtempSync, readFileSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import type { Json } from './fixtures'

export type Key = { path: string; public: string }

// idk is the command line `make e2e` builds.
const idk = process.env.IDK ?? fileURLToPath(new URL('../../bin/idk', import.meta.url))

const keyDirs: string[] = []
process.on('exit', () => {
  for (const dir of keyDirs) rmSync(dir, { recursive: true, force: true })
})

export function newKey(comment: string): Key {
  const dir = mkdtempSync(join(tmpdir(), 'e2e-ssh-'))
  keyDirs.push(dir)
  const path = join(dir, 'key')
  execFileSync('ssh-keygen', ['-q', '-t', 'ed25519', '-N', '', '-C', comment, '-f', path])
  return { path, public: readFileSync(`${path}.pub`, 'utf8').trim() }
}

// tunnel is the address of a workspace's SSH tunnel, as its page shows it.
export function tunnel(workspace: Json): string {
  const url = new URL(workspace.endpoints.find((e: Json) => e.protocol === 'ssh').url)
  url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:'
  url.pathname = url.pathname.replace(/\/?$/, '/')
  return url.toString()
}

export function ssh(workspace: Json, key: Key, command: string, user = 'idekube') {
  return spawnSync(
    'ssh',
    [
      ...['-i', key.path, '-o', 'StrictHostKeyChecking=no', '-o', 'UserKnownHostsFile=/dev/null'],
      ...['-o', 'BatchMode=yes', '-o', 'LogLevel=ERROR'],
      ...['-o', `ProxyCommand="${idk}" ssh --stdio ${tunnel(workspace)}`],
      `${user}@idekube-${workspace.id}`,
      command,
    ],
    { encoding: 'utf8', timeout: 60_000 },
  )
}
