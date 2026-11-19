import type { Component } from 'vue'
import type { RouteRecordRaw } from 'vue-router'
import type { Locale } from '@/i18n'
import type { Permission } from '@/lib/permissions'

/**
 * Where a plugin's components appear in the platform's pages.
 *
 * - `header`: the page header, next to the preferences.
 * - `workspace.form`: a section of the form that creates a workspace. It gets
 *   `extensions`, what the workspace asks of plugins, and emits
 *   `update:extensions` with its own key set or removed; it also gets
 *   `template` and `team`.
 * - `workspace.detail`: a section of a workspace's drawer; gets `workspace`.
 */
export type SlotName = 'header' | 'workspace.form' | 'workspace.detail'

export interface PluginNav {
  /** The name of one of the plugin's routes. */
  route: string
  icon: Component
  group: 'main' | 'admin'
  permission?: Permission
}

export interface PluginTab {
  value: string
  component: Component
}

/**
 * A plugin's part of the UI, shown while the plugin is on. Labels are
 * looked up under `plugins.<name>.` in its messages: `nav.<route>` for its
 * routes and `tabs.<value>` for its tabs. Its `errors` join the platform's,
 * which turn an error's code into words.
 */
export interface PluginDefinition {
  name: string
  /** Pages inside the platform's shell. */
  routes?: RouteRecordRaw[]
  /**
   * Pages on their own, e.g. inside another site's frame. Under /lti/ they
   * may be framed by any https site; each signs its visitor in itself.
   */
  bare?: RouteRecordRaw[]
  nav?: PluginNav[]
  slots?: Partial<Record<SlotName, Component>>
  /** Tabs of the profile page. */
  profileTabs?: PluginTab[]
  messages?: Partial<Record<Locale, Record<string, unknown>>>
}

export const definePlugin = (plugin: PluginDefinition) => plugin
