import type { Schemas } from '@/api/client'

/** A permission some module of the platform declares, plugins' included. */
export type Permission = Schemas['PermissionName']

/** A single permission, or several of which holding any one suffices. */
export type PermissionRequirement = Permission | readonly Permission[]

export const allows = (granted: readonly string[], permission: PermissionRequirement): boolean =>
  granted.includes('*') ||
  (typeof permission === 'string'
    ? granted.includes(permission)
    : permission.some((p) => granted.includes(p)))
