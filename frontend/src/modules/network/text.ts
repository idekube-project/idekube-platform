import type { Composer } from 'vue-i18n'

export interface Traffic {
  protocol: string
  ports?: string
}

/** What traffic a rule is about, e.g. "TCP 22" or "all traffic". */
export function traffic(t: Composer['t'], { protocol, ports }: Traffic) {
  if (protocol === 'any') {
    return ports ? t('modules.network.anyOn', { ports }) : t('modules.network.all')
  }
  return ports ? `${protocol.toUpperCase()} ${ports}` : protocol.toUpperCase()
}
