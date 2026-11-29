import { i18n } from '@/i18n'

/** What the API asks of a string, as its schema says. */
export interface Rule {
  pattern?: string
  minLength?: number
  maxLength?: number
  check?: (value: string) => string | undefined
}

/**
 * The forms of string the API takes, by their pattern, each told in words
 * under `form.rules.<name>`. A test checks that every pattern of the API's
 * schemas is one of them.
 */
export const forms: Record<string, string> = {
  '^[a-z0-9]([-a-z0-9]*[a-z0-9])?$': 'label',
  '^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$': 'claimName',
  '^[a-z0-9][a-z0-9-]*$': 'slug',
  '^[a-z0-9][a-z0-9-]{0,31}$': 'slug',
  '^[a-z][a-z0-9_]{0,31}$': 'role',
  '^[A-Za-z0-9][A-Za-z0-9._@-]{0,63}$': 'username',
  '^[A-Za-z_][A-Za-z0-9_]*$': 'variable',
  '^/[^\\s]*$': 'absolutePath',
  '^(/[^/].*)?$': 'home',
  '^/([^/].*)?$': 'home',
  '^/[A-Za-z0-9._~/-]*$': 'urlPath',
  '^(/[A-Za-z0-9._~/?=&%-]*)?$': 'urlPath',
  '^(#[0-9a-fA-F]{6})?$': 'colour',
  '^https?://\\S+$': 'url',
  '^[^\\s~^:?*\\[\\\\]*$': 'gitRef',
  '^[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*$': 'relativePath',
  '^/?[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*$': 'clonePath',
  '^([A-Za-z0-9-]+)?$': 'httpHeader',
}

/** The rules of the strings that forms name by hand. */
export const rules = {
  // A DNS label: what Kubernetes names objects by.
  label: { pattern: '^[a-z0-9]([-a-z0-9]*[a-z0-9])?$', maxLength: 63 },
  // A Kubernetes DNS subdomain PVC name, excluding IDEKube's reserved "vol-" prefix.
  claimName: {
    pattern: '^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$',
    maxLength: 253,
    check: (value: string) =>
      value.startsWith('vol-') ? i18n.global.t('form.rules.claimNamePrefix') : undefined,
  },
  slug: { pattern: '^[a-z0-9][a-z0-9-]*$', maxLength: 64 },
  role: { pattern: '^[a-z][a-z0-9_]{0,31}$' },
  username: { pattern: '^[A-Za-z0-9][A-Za-z0-9._@-]{0,63}$' },
  variable: { pattern: '^[A-Za-z_][A-Za-z0-9_]*$', maxLength: 128 },
  absolutePath: { pattern: '^/[^\\s]*$', maxLength: 256 },
} satisfies Record<string, Rule>

const length = (value: string) => [...value].length

/**
 * What is wrong with a value under a rule, in words; undefined when nothing
 * is. An empty value is left to `required`.
 */
export function violation(value: string | null | undefined, rule: Rule): string | undefined {
  const { t } = i18n.global
  if (!value) return undefined
  if (rule.maxLength !== undefined && length(value) > rule.maxLength)
    return t('form.tooLong', { n: rule.maxLength })
  if (rule.minLength !== undefined && length(value) < rule.minLength)
    return t('form.tooShort', { n: rule.minLength })
  if (rule.pattern && !new RegExp(rule.pattern, 'u').test(value))
    return t(`form.rules.${forms[rule.pattern] ?? 'other'}`)
  if (rule.check) return rule.check(value)
  return undefined
}
