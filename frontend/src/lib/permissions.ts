import type { Schemas } from '@/api/client'

/** A permission some module of the platform declares, plugins' included. */
export type Permission = Schemas['PermissionName']

export const allows = (granted: readonly string[], permission: Permission): boolean =>
  granted.includes('*') || granted.includes(permission)
