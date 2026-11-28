/**
 * Validates that a Canvas LMS URL (deep-link return URL or OAuth authorize URL)
 * uses http(s) without embedded credentials and matches the registered LMS origin.
 */
export function isSafeLmsUrl(raw: string, baseUrl: string | null | undefined): boolean {
  if (!raw || !baseUrl) return false
  try {
    const target = new URL(raw)
    const base = new URL(baseUrl)
    if (target.protocol !== 'http:' && target.protocol !== 'https:') return false
    if (base.protocol !== 'http:' && base.protocol !== 'https:') return false
    if (target.username || target.password) return false
    return target.origin === base.origin
  } catch {
    return false
  }
}
