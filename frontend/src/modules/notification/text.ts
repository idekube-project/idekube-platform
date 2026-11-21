import { useI18n } from 'vue-i18n'
import type { Schemas } from '@/api/client'

export type Notification = Schemas['NotificationOut']

/**
 * Where a kind of notification is worded: among the messages of the module
 * that declares it, under notices, or here for this module's own.
 */
export const kindKey = (kind: string) =>
  kind.includes('.') ? `notices.${kind}` : `modules.notification.kinds.${kind}`

/** What a notification says: an announcement's own words, or its kind's message. */
export function useNotificationText() {
  const { t, te } = useI18n()
  return (n: Notification) => {
    const key = kindKey(n.kind)
    if (n.title || !te(`${key}.title`)) return { title: n.title || n.kind, body: n.body }
    return { title: t(`${key}.title`, n.params), body: t(`${key}.body`, n.params) }
  }
}
