export type Permission =
  | 'workspace:manage'
  | 'storage:manage'
  | 'user:read'
  | 'user:write'
  | 'template:write'
  | 'audit:read'
  | 'settings:read'
  | 'settings:write'

export const allows = (granted: readonly string[], permission: Permission): boolean =>
  granted.includes('*') || granted.includes(permission)
