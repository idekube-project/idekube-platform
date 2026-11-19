import { ApiError } from '@/api/client'
import { i18n } from '.'

export function errorText(error: unknown): string {
  if (!(error instanceof ApiError)) return i18n.global.t('errors.network')
  return bodyText(error)
}

// bodyText says what an error body means, in the reader's language when the
// code is known, else as the server wrote it. A translation may quote the
// server's message, for what it names: {message}.
export function bodyText({ code, message }: { code: string; message: string }): string {
  const { t, te } = i18n.global
  const key = `errors.${code}`
  return te(key) ? t(key, { message }) : message
}
