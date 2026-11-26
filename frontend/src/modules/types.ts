import type { Component } from 'vue'
import type { RouteRecordRaw } from 'vue-router'

/**
 * Where a module's components appear in the platform's pages.
 *
 * - `header`: the page header, next to the preferences.
 * - `workspace.form`: a section of the form that creates a workspace. It gets
 *   `asked`, what the workspace asks of the module under its name, and
 *   emits `update:asked` with it, undefined to ask nothing; it also gets
 *   `template`, `team` and optional `mounts`.
 * - `workspace.edit`: a live-saving section on a workspace's edit page, below
 *   the main form; gets `workspace`, optional `mounts` and optional `card` flag.
 * - `workspace.detail`: a section of a workspace's drawer; gets `workspace`
 *   and optional `mounts`.
 * - `workspace.badge`: next to a workspace's name in the list; gets
 *   `workspace`.
 * - `logo`: the platform's mark, in the sidebar and on the sign-in page,
 *   instead of the default one; gets `size`, `sm` or `lg`.
 */
export type SlotName =
  | 'header'
  | 'workspace.form'
  | 'workspace.edit'
  | 'workspace.detail'
  | 'workspace.badge'
  | 'root'
  | 'logo'

// Where the settings page lists a section: the groups of its navigation.
export type SettingsGroup = 'general' | 'access' | 'resources' | 'infrastructure' | 'integrations'

/**
 * What a module paints every page with, the sign-in page's too: CSS custom
 * properties set on <html> in each theme, the tab's icon, and an optional
 * logo that the tab's icon follows when no custom favicon is set.
 */
export interface Paint {
  light: Record<string, string>
  dark: Record<string, string>
  favicon?: string
  faviconType?: string
  logo?: string
  logoType?: string
}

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
   * (integrations unless it says) and the icon it shows them by, or the
   * route of its own page that edits them, which leaves them off the
   * settings page.
   */
  settings?: { group?: SettingsGroup; icon?: Component; page?: string }
  /**
   * How it paints the pages, from what it tells the UI; undefined paints
   * nothing. The platform applies it, and keeps it to paint the next visit
   * before anything is loaded.
   */
  paint?: (told: never) => Paint | undefined
  /** Tabs of the profile page. */
  profileTabs?: ModuleTab[]
}

export const defineModule = (module: ModuleDefinition) => module
