const MAX_SLUG_LEN = 64
const IPV4 = /^\d{1,3}(?:\.\d{1,3}){3}$/

function toSlug(raw: string): string {
  return raw
    .toLowerCase()
    .replace(/[^a-z0-9-]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, MAX_SLUG_LEN)
    .replace(/-+$/, '')
}

function deduplicate(base: string, existing: ReadonlySet<string>): string {
  if (!base) return ''
  if (!existing.has(base)) return base
  for (let n = 2; n < 10_000; n++) {
    const suffix = `-${n}`
    const stem = base.slice(0, MAX_SLUG_LEN - suffix.length).replace(/-+$/, '')
    const candidate = `${stem}${suffix}`
    if (!existing.has(candidate)) return candidate
  }
  return base
}

/**
 * Derives a valid, unique Git host slug from its base URL and kind.
 * Handles single-label hosts, IPv4/IPv6 addresses, and duplicate org subdomains.
 */
export function suggestHostSlug(
  baseUrl: string,
  kind: string,
  existingNames: ReadonlyArray<string> = [],
): string {
  let hostname: string
  try {
    const parsed = new URL(baseUrl.trim())
    if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') return ''
    hostname = parsed.hostname.toLowerCase().replace(/^\[|\]$/g, '')
  } catch {
    return ''
  }
  if (!hostname) return ''

  const existing = new Set(existingNames.map((n) => n.toLowerCase()))
  const fallback = toSlug(kind) || 'git'

  // IPv4 / IPv6 addresses: derive from the provider kind rather than a numeric octet.
  if (IPV4.test(hostname) || hostname.includes(':')) {
    return deduplicate(fallback, existing)
  }

  const parts = hostname.split('.').filter(Boolean)
  if (!parts.length) return deduplicate(fallback, existing)

  // Single-label hosts (e.g. http://gitea:3000, http://localhost:3000) and two-label hosts (github.com).
  if (parts.length <= 2) {
    return deduplicate(toSlug(parts[0]!) || fallback, existing)
  }

  // Multi-label subdomains (e.g. gitlab.corp.com vs gitea.corp.com): keep the
  // subdomain prefix so sibling services under one org do not collide.
  const trimmed = parts[0] === 'www' ? parts.slice(1) : parts
  const primary =
    trimmed.length <= 2 ? toSlug(trimmed[0] ?? '') : toSlug(trimmed.slice(0, -1).join('-'))
  return deduplicate(primary || fallback, existing)
}
