import type { Component } from 'vue'
import type { RouteRecordRaw } from 'vue-router'
import type { Locale } from '@/i18n'

/**
 * Where a module's components appear in the platform's pages.
 *
 * - `header`: the page header, next to the preferences.
 * - `workspace.form`: a section of the form that creates a workspace. It gets
 *   `asked`, what the workspace asks of the module under its name, and
 *   emits `update:asked` with it, undefined to ask nothing; it also gets
 *   `template` and `team`.
 * - `workspace.detail`: a section of a workspace's drawer; gets `workspace`.
 * - `workspace.badge`: next to a workspace's name in the list; gets
 *   `workspace`.
 */
export type SlotName = 'header' | 'workspace.form' | 'workspace.detail' | 'workspace.badge'

// Where the settings page lists a section: the groups of its navigation.
export type SettingsGroup = 'general' | 'access' | 'resources' | 'infrastructure' | 'integrations'

export interface ModuleTab {
  value: string
  component: Component
}

/**
 * A module's part of the UI, a plugin's shown while the plugin is on. Labels
 * are looked up under `modules.<name>.` in its messages: `nav.<route>` for its
 * routes and `tabs.<value>` for its tabs. Its `errors` join the platform's,
 * which turn an error's code into words.
 */
export interface ModuleDefinition {
  name: string
  /** Pages inside the platform's shell. */
  routes?: RouteRecordRaw[]
  /**
   * Pages on their own, e.g. inside another site's frame. Under /lti/ they
   * may be framed by any https site; each signs its visitor in itself.
   */
  bare?: RouteRecordRaw[]
  slots?: Partial<Record<SlotName, Component>>
  /**
   * Its settings sections: the group the settings page lists them in
   * (integrations unless it says), or the route of its own page that edits
   * them, which leaves them off the settings page.
   */
  settings?: { group?: SettingsGroup; page?: string }
  /** Tabs of the profile page. */
  profileTabs?: ModuleTab[]
  messages?: Partial<Record<Locale, Record<string, unknown>>>
}

export const defineModule = (module: ModuleDefinition) => module
