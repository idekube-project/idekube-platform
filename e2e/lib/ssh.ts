// SSH into workspaces as people do: through the WebSocket tunnel of their
// SSH endpoint, with keys ssh-keygen made.
import { execFileSync, spawnSync } from 'node:child_process'
import { mkdtempSync, readFileSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import type { Json } from './fixtures'

export type Key = { path: string; public: string }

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

// tunnel is where websocat reaches a workspace's SSH endpoint.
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
      ...['-o', 'BatchMode=yes', '-o', 'LogLevel=ERROR', '-o', `ProxyCommand=websocat --binary ${tunnel(workspace)}`],
      `${user}@idekube-${workspace.id}`,
      command,
    ],
    { encoding: 'utf8', timeout: 60_000 },
  )
}
