import {
  HandCoins,
  Box,
  HardDrive,
  LayoutTemplate,
  ListChecks,
  Puzzle,
  ScrollText,
  Server,
  Settings,
  ShieldCheck,
  Users,
  UsersRound,
} from 'lucide-vue-next'
import type { Component } from 'vue'
import { createRouter, createWebHistory, type RouteRecordRaw } from 'vue-router'
import {
  hasStoredSession,
  refresh,
  sessionRestoreError,
  signedIn,
  storeInvitation,
} from './api/auth'
import { meQuery, metaQuery, queryClient } from './api/query'
import { allows, type PermissionRequirement } from './lib/permissions'
import { modules } from './modules'

declare module 'vue-router' {
  interface RouteMeta {
    public?: boolean
    permission?: PermissionRequirement
    nav?: string
    /** The module whose page it is, which labels it among its messages. */
    module?: string
    /** Set when that module is a plugin: the page is reachable only while it is on. */
    plugin?: boolean
    /** Message key of the page's title, instead of nav.<nav or name>. */
    title?: string
    /** Message key of what the page is for, said under its title. */
    hint?: string
    /**
     * The page's place in the sidebar, shown to whoever holds its
     * permission; one at the end stays after the modules' pages.
     */
    menu?: { group: MenuGroup; icon: Component; end?: boolean }
  }
}

/** The sections of the sidebar: one's own work, then administration's. */
export const menuGroups = ['main', 'people', 'operations', 'integrations', 'platform'] as const
export type MenuGroup = (typeof menuGroups)[number]

// A module's pages sit in the shell beside the platform's own.
const moduleRoutes = modules.flatMap(({ name, plugin, routes }) =>
  (routes ?? []).map((route) => ({
    ...route,
    meta: {
      module: name,
      plugin,
      title: `modules.${name}.nav.${String(route.meta?.nav ?? route.name)}`,
      ...route.meta,
    },
  })),
)

/** The pages inside the shell, the modules' last, in the sidebar's order. */
export const pages: RouteRecordRaw[] = [
  {
    path: '',
    name: 'workspaces',
    component: () => import('./pages/Workspaces.vue'),
    meta: { menu: { group: 'main', icon: Box } },
  },
  {
    path: 'workspaces/new',
    name: 'workspace-new',
    component: () => import('./pages/WorkspaceEdit.vue'),
    meta: { nav: 'workspaces' },
  },
  {
    path: 'workspaces/:id/edit',
    name: 'workspace-edit',
    component: () => import('./pages/WorkspaceEdit.vue'),
    meta: { nav: 'workspaces' },
  },
  {
    path: 'volumes',
    name: 'volumes',
    component: () => import('./pages/Volumes.vue'),
    meta: { menu: { group: 'main', icon: HardDrive } },
  },
  {
    path: 'volumes/new',
    name: 'volume-new',
    component: () => import('./pages/VolumeEdit.vue'),
    meta: { nav: 'volumes' },
  },
  {
    path: 'volumes/:id/edit',
    name: 'volume-edit',
    component: () => import('./pages/VolumeEdit.vue'),
    meta: { nav: 'volumes' },
  },
  {
    path: 'templates',
    name: 'templates',
    component: () => import('./pages/Templates.vue'),
    meta: { menu: { group: 'main', icon: LayoutTemplate } },
  },
  {
    path: 'templates/new',
    name: 'template-new',
    component: () => import('./pages/TemplateEdit.vue'),
    meta: { permission: 'template:author', nav: 'templates' },
  },
  {
    path: 'templates/:id',
    name: 'template',
    component: () => import('./pages/Template.vue'),
    meta: { nav: 'templates' },
  },
  {
    path: 'templates/:id/edit',
    name: 'template-edit',
    component: () => import('./pages/TemplateEdit.vue'),
    meta: { nav: 'templates' },
  },
  {
    path: 'teams',
    name: 'teams',
    component: () => import('./pages/Teams.vue'),
    meta: { menu: { group: 'main', icon: UsersRound } },
  },
  {
    path: 'teams/new',
    name: 'team-new',
    component: () => import('./pages/TeamNew.vue'),
    meta: { permission: 'team:create', nav: 'teams', title: 'team.create' },
  },
  {
    path: 'teams/:id',
    name: 'team',
    component: () => import('./pages/Team.vue'),
    meta: { nav: 'teams', title: 'nav.team' },
  },
  {
    path: 'users',
    name: 'users',
    component: () => import('./pages/Users.vue'),
    meta: { menu: { group: 'people', icon: Users }, permission: 'user:read' },
  },
  {
    path: 'users/new',
    name: 'user-new',
    component: () => import('./pages/UserEdit.vue'),
    meta: { permission: 'user:write', nav: 'users' },
  },
  {
    path: 'users/:id/edit',
    name: 'user-edit',
    component: () => import('./pages/UserEdit.vue'),
    meta: { permission: 'user:write', nav: 'users' },
  },
  {
    path: 'roles',
    name: 'roles',
    component: () => import('./pages/Roles.vue'),
    meta: {
      menu: { group: 'people', icon: ShieldCheck },
      permission: 'role:read',
      hint: 'roles.intro',
    },
  },
  {
    path: 'billing',
    name: 'billing',
    component: () => import('./pages/Billing.vue'),
    meta: {
      menu: { group: 'people', icon: HandCoins },
      permission: ['billing:read', 'billing:manage', 'billing:credit', 'billing:quota'],
    },
  },
  {
    path: 'billing/plans/new',
    name: 'plan-new',
    component: () => import('./pages/PlanEdit.vue'),
    meta: { permission: 'billing:manage', nav: 'billing' },
  },
  {
    path: 'billing/plans/:id/edit',
    name: 'plan-edit',
    component: () => import('./pages/PlanEdit.vue'),
    meta: { permission: 'billing:manage', nav: 'billing' },
  },
  {
    path: 'audit',
    name: 'audit',
    component: () => import('./pages/Audit.vue'),
    meta: { menu: { group: 'operations', icon: ScrollText }, permission: 'audit:read' },
  },
  {
    path: 'jobs',
    name: 'jobs',
    component: () => import('./pages/Jobs.vue'),
    meta: { menu: { group: 'operations', icon: ListChecks }, permission: 'job:read' },
  },
  {
    path: 'workers',
    name: 'workers',
    component: () => import('./pages/Workers.vue'),
    meta: {
      menu: { group: 'operations', icon: Server },
      permission: 'worker:read',
      hint: 'worker.enrollHint',
    },
  },
  {
    path: 'workers/new',
    name: 'worker-new',
    component: () => import('./pages/WorkerEnroll.vue'),
    meta: { permission: 'worker:manage', nav: 'workers', title: 'worker.enrollPageTitle' },
  },
  {
    path: 'workers/:id',
    name: 'worker',
    component: () => import('./pages/Worker.vue'),
    meta: { permission: 'worker:read', nav: 'workers' },
  },
  {
    path: 'workers/:id/install',
    name: 'worker-install',
    component: () => import('./pages/WorkerEnroll.vue'),
    meta: { permission: 'worker:manage', nav: 'workers', title: 'worker.installPageTitle' },
  },
  {
    path: 'plugins',
    name: 'plugins',
    component: () => import('./pages/Plugins.vue'),
    meta: { menu: { group: 'platform', icon: Puzzle, end: true }, permission: 'settings:read' },
  },
  {
    path: 'settings',
    name: 'settings',
    component: () => import('./pages/Settings.vue'),
    meta: { menu: { group: 'platform', icon: Settings, end: true }, permission: 'settings:read' },
  },
  { path: 'profile', name: 'profile', component: () => import('./pages/Profile.vue') },
  { path: 'device', name: 'device', component: () => import('./pages/DeviceAuth.vue') },
  {
    path: 'invitations',
    name: 'invitations',
    component: () => import('./pages/Invitations.vue'),
  },
  ...moduleRoutes,
]

const hasControlOrBackslash = (s: string) => {
  for (let i = 0; i < s.length; i++) {
    const code = s.charCodeAt(i)
    if (code <= 0x1f || code === 0x7f || code === 0x5c) return true
  }
  return false
}

const isLoginPath = (s: string) =>
  s === '/login' || s.startsWith('/login?') || s.startsWith('/login/')

export function safeNext(value: unknown) {
  if (typeof value !== 'string') return '/'
  const next = value.split('#', 1)[0]!
  return next.startsWith('/') &&
    !next.startsWith('//') &&
    !hasControlOrBackslash(next) &&
    !isLoginPath(next)
    ? next
    : '/'
}

function loginRedirect(to: { name?: unknown; hash: string; fullPath: string }) {
  if (to.name === 'invitations' && to.hash) storeInvitation(to.hash.slice(1))
  return { name: 'login', query: { next: safeNext(to.fullPath) } }
}

export const router = createRouter({
  history: createWebHistory(),
  routes: [
    {
      path: '/login',
      name: 'login',
      component: () => import('./pages/Login.vue'),
      meta: { public: true },
    },
    {
      path: '/login/callback',
      component: () => import('./pages/LoginCallback.vue'),
      meta: { public: true },
    },
    {
      path: '/forgot-password',
      component: () => import('./pages/ForgotPassword.vue'),
      meta: { public: true },
    },
    {
      path: '/reset-password',
      component: () => import('./pages/ResetPassword.vue'),
      meta: { public: true },
    },
    { path: '/workspaces/:id/open', component: () => import('./pages/WorkspaceOpen.vue') },
    {
      path: '/',
      component: () => import('./components/AppShell.vue'),
      children: [...pages],
    },
    ...modules.flatMap(({ name, plugin, bare }) =>
      (bare ?? []).map((route) => ({
        ...route,
        meta: { module: name, plugin, public: true, ...route.meta },
      })),
    ),
    { path: '/:rest(.*)*', redirect: '/' },
  ],
})

export async function checkRouteAccess(to: {
  meta: { plugin?: boolean; module?: string; permission?: PermissionRequirement }
}) {
  const [meta, me] = await Promise.all([
    to.meta.plugin ? queryClient.ensureQueryData(metaQuery) : undefined,
    to.meta.permission ? queryClient.ensureQueryData(meQuery) : undefined,
  ])
  if (meta && !meta.plugins.includes(to.meta.module!)) return { name: 'workspaces' as const }
  if (me && to.meta.permission && !allows(me.permissions, to.meta.permission))
    return { name: 'workspaces' as const }
  return undefined
}

router.beforeEach(async (to) => {
  if (to.meta.public) {
    // Only restore an existing session on /login so already signed-in users go
    // straight to their destination; never block callbacks, password reset, or
    // bare public routes, and skip network requests when no token is stored.
    if (
      to.name === 'login' &&
      !signedIn.value &&
      hasStoredSession() &&
      !sessionRestoreError.value
    ) {
      await refresh()
    }
    return
  }
  if (!signedIn.value) {
    if (hasStoredSession()) await refresh()
    if (!signedIn.value) {
      // Preserve the current URL when a refresh token still exists and restoration
      // failed transiently; App.vue renders a retryable recovery screen.
      if (sessionRestoreError.value && hasStoredSession()) return
      return loginRedirect(to)
    }
  }
  try {
    return await checkRouteAccess(to)
  } catch {
    if (!signedIn.value) {
      if (sessionRestoreError.value && hasStoredSession()) return
      return loginRedirect(to)
    }
    // Leave transient meta/me failures to the mounted page's error state rather
    // than rejecting the navigation.
  }
})
