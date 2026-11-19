import type { CanvasPermission } from './canvas/permissions'
import type { NotificationPermission } from './notification/permissions'

/**
 * The permissions the plugins' UI checks: a union of each plugin's own,
 * kept apart from their components so that the permission type stays light.
 */
export type PluginPermission = NotificationPermission | CanvasPermission
