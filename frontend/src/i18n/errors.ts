import { ApiError, HTTP_STATUS_CODES } from '@/api/client'
import { i18n } from '.'

export interface ErrorDetail {
  location?: string
  message: string
}

const HTTP_STATUS_LABELS: Record<number, string> = {
  ...HTTP_STATUS_CODES,
  502: 'bad_gateway',
  503: 'service_unavailable',
  504: 'gateway_timeout',
}

function isCancelled(error: unknown, depth = 0): boolean {
  if (!error || typeof error !== 'object' || depth > 4) return false
  if (error instanceof DOMException) {
    return error.name === 'NotAllowedError' || error.name === 'AbortError'
  }
  const err = error as { name?: unknown; code?: unknown; cause?: unknown }
  if (err.name === 'NotAllowedError' || err.name === 'AbortError') return true
  if (err.code === 'ERROR_CEREMONY_ABORTED') return true
  if (err.cause !== undefined && isCancelled(err.cause, depth + 1)) return true
  return false
}

function isNetworkError(error: unknown): boolean {
  if (!(error instanceof TypeError)) return false
  const msg = error.message.toLowerCase()
  return (
    msg.includes('fetch') ||
    msg.includes('network') ||
    msg.includes('load failed') ||
    msg.includes('connection')
  )
}

function hasLeafMessage(key: string): boolean {
  const { te, tm } = i18n.global
  if (!te(key)) return false
  const raw = tm(key)
  return typeof raw === 'string' || typeof raw === 'function'
}

function formatQuotaResource(raw: string): string {
  if (raw.startsWith('gpu:')) {
    return `${i18n.global.t('resources.gpu')} (${raw.slice(4)})`
  }
  return raw
}

export function errorText(error: unknown): string {
  if (error instanceof ApiError) {
    const code =
      (!error.code || error.code === 'unknown') && error.status in HTTP_STATUS_LABELS
        ? HTTP_STATUS_LABELS[error.status]!
        : error.code
    return bodyText({ code, message: error.message })
  }
  if (isCancelled(error)) return i18n.global.t('errors.cancelled')
  if (isNetworkError(error)) return i18n.global.t('errors.network')
  return i18n.global.t('errors.unknown')
}

export function diagnosticText(error: unknown): string {
  const summary = errorText(error)
  if (!(error instanceof ApiError)) return summary
  const detail = error.message.trim()
  const status = error.status ? `HTTP ${error.status}` : ''
  return [
    summary,
    [status, error.code, detail !== status && !summary.includes(detail) ? detail : '']
      .filter(Boolean)
      .join(' · '),
    error.requestId ? `X-Request-ID ${error.requestId}` : '',
  ]
    .filter(Boolean)
    .join('\n')
}

// bodyText says what an error body means, in the reader's language when the
// code is known, else as the server wrote it. A translation may quote the
// server's message, for what it names: {message}.
export function bodyText({ code, message }: { code: string; message: string }): string {
  const { t } = i18n.global
  if (code) {
    const key = `errors.${code}`
    if (hasLeafMessage(key)) return t(key, { message })
    for (const family of ['quota_exceeded', 'member_quota_exceeded'] as const) {
      const prefix = `${family}.`
      if (code.startsWith(prefix)) {
        const suffix = code.slice(prefix.length)
        if (suffix) {
          return t(`errors.${family}.other`, { resource: formatQuotaResource(suffix) })
        }
      }
    }
  }
  const fallback = message?.trim()
  return fallback || t('errors.unknown')
}

// statusText says why the platform cannot get a resource where it should
// be, by its code, or else what its worker said of it.
export function statusText(
  resource: { status_code?: string; status_message: string },
  detailed = false,
): string {
  const { status_code: code, status_message: message } = resource
  if (!code) return message
  const { t } = i18n.global
  const summary = hasLeafMessage(`status.${code}`)
    ? t(`status.${code}`)
    : bodyText({ code, message })
  if (!detailed) return summary
  return [
    summary,
    [code, summary.includes(message) ? '' : message].filter(Boolean).join(' · '),
  ].join('\n')
}

/**
 * Maps structured validation details on an ApiError to field names, stripping
 * leading request-section prefixes such as `body.` or `query.`.
 */
export function fieldErrors(error: unknown): Record<string, string> {
  if (!(error instanceof ApiError)) return {}
  const details = (error as ApiError & { details?: readonly ErrorDetail[] }).details
  if (!Array.isArray(details) || !details.length) return {}
  const out: Record<string, string> = {}
  for (const detail of details) {
    if (!detail || typeof detail.message !== 'string' || !detail.message.trim()) continue
    const field = (detail.location ?? '').replace(/^(?:body|query|path|header)\./, '').trim()
    if (!field || field in out) continue
    out[field] = detail.message
  }
  return out
}
