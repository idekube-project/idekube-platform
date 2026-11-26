/** A writable volume mount path offered alongside $HOME as a clone target. */
export interface MountOption {
  path: string
  name?: string
  readOnly?: boolean
}

export const CUSTOM_MOUNT = '__custom__'

export function normalizeMountPath(path: string): string {
  const trimmed = path.trim().replace(/\/+$/, '')
  return trimmed.startsWith('/') && trimmed.length > 1 ? trimmed : ''
}

export function writableMounts(mounts: MountOption[] | undefined): MountOption[] {
  const seen = new Set<string>()
  const out: MountOption[] = []
  for (const m of mounts ?? []) {
    if (m.readOnly) continue
    const path = normalizeMountPath(m.path)
    if (!path || seen.has(path)) continue
    seen.add(path)
    out.push({ path, name: m.name })
  }
  return out
}

export function repoNameFromUrl(url: string): string {
  const trimmed = url.trim().replace(/\/+$/, '')
  if (!trimmed) return ''
  const base = (trimmed.split('/').pop() ?? '').replace(/\.git$/, '')
  return base === '.' || base === '..' ? '' : base
}

export function effectiveCloneDir(repo: { url: string; dir?: string }): string {
  return repo.dir?.trim() || repoNameFromUrl(repo.url)
}

export function displayCloneDir(repo: { url: string; dir?: string }): string {
  const dir = effectiveCloneDir(repo)
  if (!dir) return '~/'
  return dir.startsWith('/') ? dir : `~/${dir}`
}

export function stepNameForClone(repo: { url: string; dir?: string }): string {
  return `git-${effectiveCloneDir(repo).replaceAll('/', '-')}`
}

/**
 * Splits a clone directory into its base mount choice (`''` for $HOME, a
 * mounted volume prefix like `/mnt/data`, or `CUSTOM_MOUNT` for another
 * absolute path) and the editable subdirectory/path portion.
 */
export function splitCloneDir(dir: string, mounts: MountOption[]): { mount: string; sub: string } {
  const trimmed = dir.trim().replace(/\/+$/, '')
  if (!trimmed || !trimmed.startsWith('/')) {
    return { mount: '', sub: trimmed }
  }
  const sorted = [...mounts].sort((a, b) => b.path.length - a.path.length)
  for (const m of sorted) {
    if (trimmed === m.path) return { mount: m.path, sub: '' }
    if (trimmed.startsWith(`${m.path}/`)) {
      return { mount: m.path, sub: trimmed.slice(m.path.length + 1) }
    }
  }
  return { mount: CUSTOM_MOUNT, sub: trimmed }
}

/**
 * Combines a base mount choice and subdirectory into the `dir` sent to the API.
 * When a mounted volume is selected and the subdirectory is left blank, falls
 * back to the repository name derived from `repoUrl` so the mount point root
 * itself is never targeted.
 */
export function joinCloneDir(mount: string, sub: string, repoUrl = ''): string {
  if (mount === CUSTOM_MOUNT) {
    const clean = sub.trim().replace(/\/+$/, '')
    if (!clean) return ''
    return clean.startsWith('/') ? clean : `/${clean}`
  }
  const cleanSub = sub.trim().replace(/^\/+|\/+$/g, '')
  if (!mount) return cleanSub
  const leaf = cleanSub || repoNameFromUrl(repoUrl)
  return leaf ? `${mount}/${leaf}` : ''
}

export const CLONE_MODES = ['rw', 'ro', 'clone_only'] as const
export type CloneMode = (typeof CLONE_MODES)[number]

/** Reports whether a repository URL targets github.com or a configured GitHub provider. */
export function isGitHubRepo(
  rawUrl: string,
  accounts?: ReadonlyArray<{ host: string; provider: string }>,
  providers?: ReadonlyArray<{ name: string; kind: string }>,
): boolean {
  let origin: string
  let hostname: string
  try {
    const u = new URL(rawUrl.trim())
    origin = u.origin.toLowerCase()
    hostname = u.hostname.toLowerCase()
  } catch {
    return false
  }
  if (hostname === 'github.com' || hostname.endsWith('.github.com')) return true
  if (!accounts?.length || !providers?.length) return false
  const githubProviders = new Set(providers.filter((p) => p.kind === 'github').map((p) => p.name))
  return accounts.some((a) => githubProviders.has(a.provider) && a.host.toLowerCase() === origin)
}
