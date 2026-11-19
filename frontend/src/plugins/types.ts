import type { Component } from 'vue'
import type { RouteRecordRaw } from 'vue-router'
import type { Locale } from '@/i18n'
import type { Permission } from '@/lib/permissions'

/**
 * Where a plugin's components appear in the platform's pages.
 *
 * - `header`: the page header, next to the preferences.
 * - `workspace.form`: a section of the form that creates a workspace. It gets
 *   `extensions`, the object sent as the workspace's extensions, and sets its
 *   key in it, along with `template` and `team`.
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
 * routes and `tabs.<value>` for its tabs.
 */
export interface PluginDefinition {
  name: string
  /** Pages inside the platform's shell. */
  routes?: RouteRecordRaw[]
  nav?: PluginNav[]
  slots?: Partial<Record<SlotName, Component>>
  /** Tabs of the profile page. */
  profileTabs?: PluginTab[]
  messages?: Partial<Record<Locale, Record<string, unknown>>>
}

export const definePlugin = (plugin: PluginDefinition) => plugin
