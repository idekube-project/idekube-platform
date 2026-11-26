import {
  Archive,
  Bot,
  Box,
  Cloud,
  DoorOpen,
  Globe,
  HandCoins,
  KeyRound,
  ListChecks,
  Logs,
  ScrollText,
  Server,
  Shield,
  UsersRound,
} from 'lucide-vue-next'
import type { Component } from 'vue'
import type { SettingsGroup } from '@/modules/types'
import { ownerOf } from './text'

export const settingsGroups: SettingsGroup[] = [
  'general',
  'access',
  'resources',
  'infrastructure',
  'integrations',
]

// Where the settings page lists the platform's sections, and the icon it
// shows each by: that of the page of what it configures, where there is one.
const platform: Record<string, { group: SettingsGroup; icon: Component }> = {
  platform: { group: 'general', icon: Globe },
  logging: { group: 'general', icon: Logs },
  audit: { group: 'general', icon: ScrollText },
  jobs: { group: 'general', icon: ListChecks },
  auth: { group: 'access', icon: KeyRound },
  security: { group: 'access', icon: Shield },
  access: { group: 'access', icon: DoorOpen },
  mcp: { group: 'access', icon: Bot },
  teams: { group: 'resources', icon: UsersRound },
  billing: { group: 'resources', icon: HandCoins },
  workspaces: { group: 'resources', icon: Box },
  archive: { group: 'resources', icon: Archive },
  worker: { group: 'infrastructure', icon: Server },
  object_storage: { group: 'infrastructure', icon: Cloud },
}

// A module's sections go where its definition says, under integrations
// unless it names a group.
export const placeOf = (name: string): { group: SettingsGroup; icon?: Component } =>
  platform[name] ?? {
    group: ownerOf(name)?.settings?.group ?? 'integrations',
    icon: ownerOf(name)?.settings?.icon,
  }
