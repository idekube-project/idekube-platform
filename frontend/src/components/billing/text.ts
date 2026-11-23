import { useI18n } from 'vue-i18n'
import type { Schemas } from '@/api/client'
import { cores, credits, size } from '@/lib/format'

// How a quota and a credit policy read in a line.
export function useBillingText() {
  const { t, locale } = useI18n()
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
  const asked = (r: Schemas['RequestOut']) =>
    r.kind === 'plan'
      ? t('billing.askedPlan', { plan: r.plan_name ?? '—' })
      : r.kind === 'credits'
        ? t('billing.askedCredits', { n: credits(r.credits, locale.value) })
        : t('billing.askedQuota', { quota: quota(r.quota) })
  return { quota, policy, asked }
}
