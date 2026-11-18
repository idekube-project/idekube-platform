export type Permission =
  | 'workspace:manage'
  | 'storage:manage'
  | 'user:read'
  | 'role:read'
  | 'role:write'
  | 'team:create'
  | 'team:read'
  | 'team:manage'
  | 'billing:read'
  | 'billing:credit'
  | 'workspace:read'
  | 'storage:read'
  | 'user:write'
  | 'template:write'
  | 'audit:read'
  | 'job:read'
  | 'job:manage'
  | 'settings:read'
  | 'settings:write'

export const allows = (granted: readonly string[], permission: Permission): boolean =>
  granted.includes('*') || granted.includes(permission)
