import { ApiError } from '@/api/client'
import { i18n } from '.'

export function errorText(error: unknown): string {
  const { t, te } = i18n.global
  if (!(error instanceof ApiError)) return t('errors.network')
  const key = `errors.${error.code}`
  return te(key) ? t(key) : error.message
}
