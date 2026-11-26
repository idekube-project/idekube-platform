import { useI18n } from 'vue-i18n'
import type { Schemas } from '@/api/client'
import { cores, credits, size } from '@/lib/format'

export const EXPIRY_PRESETS = ['24h', '7d', '14d', '30d', '90d', '1y'] as const
export type ExpiryPreset = (typeof EXPIRY_PRESETS)[number]

export const EXPIRY_UNITS = ['h', 'd', 'w', 'm', 'y'] as const
export type ExpiryUnit = (typeof EXPIRY_UNITS)[number]

export interface ExpiryValue {
  expires_in?: string
  expires_at?: string | null
}

export function emptyExpiry(): ExpiryValue {
  return {}
}

export function expiryPayload(v: ExpiryValue): { expires_in?: string; expires_at?: string } {
  if (v.expires_at) return { expires_at: v.expires_at }
  if (v.expires_in) return { expires_in: v.expires_in }
  return {}
}

export function parseRelativeSpec(spec: string | null | undefined): {
  amount: number
  unit: ExpiryUnit
} | null {
  if (!spec) return null
  const match = /^([1-9]\d*)([hdwmy])$/.exec(spec.trim().toLowerCase())
  if (!match) return null
  return { amount: Number(match[1]), unit: match[2] as ExpiryUnit }
}

// How a quota, credit policy, expiry duration and schedule target read in a line.
export function useBillingText() {
  const { t, locale } = useI18n()
  const durationText = (spec: string | null | undefined) => {
    if (!spec) return t('billing.validity.permanent')
    const parsed = parseRelativeSpec(spec)
    if (!parsed) return spec
    return t(`billing.durationUnits.${parsed.unit}`, parsed.amount)
  }
  const quota = (q: Schemas['Quota'] | null | undefined) =>
    q
      ? [
          t('billing.workspaces', { n: q.workspaces ?? 0 }),
          `${cores(q.cpu_m ?? 0, locale.value)} vCPU`,
          size(q.memory_mb ?? 0, locale.value),
          t('billing.disk', { size: size(q.storage_mb ?? 0, locale.value) }),
          ...(q.gpu ? [t('billing.gpus', { n: q.gpu })] : []),
        ].join(' · ')
      : t('billing.platformDefault')
  const teamLimit = (n: number | null | undefined) =>
    n != null ? t('billing.maxTeams', { n }) : ''
  const policy = (p: Schemas['Policy'] | null | undefined) =>
    p
      ? [
          ...p.allowances.map((a) =>
            t(`billing.allowance.${a.period}`, { n: credits(a.credits, locale.value) }),
          ),
          ...p.limits.map((l) =>
            t(`billing.limit.${l.period}`, { n: credits(l.credits, locale.value) }),
          ),
        ].join(' · ') || t('billing.noAllowance')
      : t('billing.platformDefault')
  const targetText = (s: Schemas['CreditScheduleOut']) => {
    if (s.target_kind === 'team')
      return t('billing.schedule.targetTeamValue', { name: s.target_team_name ?? '—' })
    if (s.target_kind === 'plan')
      return t('billing.schedule.targetPlanValue', { name: s.target_plan_name ?? '—' })
    return t(`billing.schedule.targets.${s.target_kind}`)
  }
  const asked = (r: Schemas['RequestOut']) => {
    if (r.kind === 'plan') return t('billing.askedPlan', { plan: r.plan_name ?? '—' })
    if (r.kind === 'credits')
      return t('billing.askedCredits', { n: credits(r.credits, locale.value) })
    if (r.quota && r.max_owned_teams != null)
      return t('billing.askedQuota', {
        quota: `${quota(r.quota)} · ${teamLimit(r.max_owned_teams)}`,
      })
    if (r.max_owned_teams != null) return t('billing.askedMaxTeams', { n: r.max_owned_teams })
    return t('billing.askedQuota', { quota: quota(r.quota) })
  }
  return { quota, teamLimit, policy, asked, durationText, targetText }
}
