import { GraduationCap } from 'lucide-vue-next'
import { definePlugin } from '../types'
import en from './messages/en'
import fr from './messages/fr'
import zh from './messages/zh'

export default definePlugin({
  name: 'canvas',
  routes: [
    {
      path: 'canvas',
      name: 'canvas',
      component: () => import('./Platforms.vue'),
      meta: { menu: { group: 'admin', icon: GraduationCap }, permission: 'canvas:manage' },
    },
  ],
  bare: [
    { path: '/lti/deep-link/:id', component: () => import('./DeepLink.vue') },
    { path: '/lti/activities/:id', component: () => import('./Activity.vue') },
  ],
  messages: { en, zh, fr },
})
