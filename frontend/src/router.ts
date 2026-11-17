import { createRouter, createWebHistory } from 'vue-router'
import { refresh, signedIn } from './api/auth'
import { meQuery, queryClient } from './api/query'
import { allows, type Permission } from './lib/permissions'

declare module 'vue-router' {
  interface RouteMeta {
    public?: boolean
    permission?: Permission
  }
}

export const safeNext = (next: unknown) =>
  typeof next === 'string' && next.startsWith('/') && !next.startsWith('//') ? next : '/'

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
    { path: '/workspaces/:id/open', component: () => import('./pages/WorkspaceOpen.vue') },
    {
      path: '/',
      component: () => import('./components/AppShell.vue'),
      children: [
        { path: '', name: 'workspaces', component: () => import('./pages/Workspaces.vue') },
        { path: 'volumes', name: 'volumes', component: () => import('./pages/Volumes.vue') },
        { path: 'templates', name: 'templates', component: () => import('./pages/Templates.vue') },
        {
          path: 'users',
          name: 'users',
          component: () => import('./pages/Users.vue'),
          meta: { permission: 'user:read' },
        },
        {
          path: 'audit',
          name: 'audit',
          component: () => import('./pages/Audit.vue'),
          meta: { permission: 'audit:read' },
        },
        {
          path: 'settings',
          name: 'settings',
          component: () => import('./pages/Settings.vue'),
          meta: { permission: 'settings:read' },
        },
        { path: 'profile', name: 'profile', component: () => import('./pages/Profile.vue') },
      ],
    },
    { path: '/:rest(.*)*', redirect: '/' },
  ],
})

const restored = refresh()

router.beforeEach(async (to) => {
  await restored
  if (to.meta.public) return
  if (!signedIn.value) return { name: 'login', query: { next: to.fullPath } }
  if (!to.meta.permission) return
  const me = await queryClient.ensureQueryData(meQuery)
  if (!allows(me.permissions, to.meta.permission)) return { name: 'workspaces' }
})
