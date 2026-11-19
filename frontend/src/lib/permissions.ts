import type { PluginPermission } from '@/plugins/permissions'

export type Permission =
  | PluginPermission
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
  | 'template:author'
  | 'template:review'
  | 'template:read'
  | 'template:manage'
  | 'audit:read'
  | 'job:read'
  | 'job:manage'
  | 'worker:read'
  | 'worker:manage'
  | 'settings:read'
  | 'settings:write'

export const allows = (granted: readonly string[], permission: Permission): boolean =>
  granted.includes('*') || granted.includes(permission)
