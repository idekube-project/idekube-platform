import { GraduationCap } from 'lucide-vue-next'
import { defineAsyncComponent } from 'vue'
import { defineModule } from '@/modules/types'
import en from './messages/en'
import fr from './messages/fr'
import zh from './messages/zh'

export default defineModule({
  name: 'canvas',
  routes: [
    {
      path: 'canvas',
      name: 'canvas',
      component: () => import('./Platforms.vue'),
      meta: { menu: { group: 'integrations', icon: GraduationCap }, permission: 'canvas:manage' },
    },
  ],
  // The picker opens in the LMS's frame, where IDEKube's session does not
  // reach; what opens in a tab of its own asks to sign in.
  bare: [
    { path: '/lti/deep-link/:id', component: () => import('./DeepLink.vue') },
    {
      path: '/lti/launches/:id',
      component: () => import('./Launch.vue'),
      meta: { public: false },
    },
    {
      path: '/lti/activities/:id',
      component: () => import('./Activity.vue'),
      meta: { public: false },
    },
  ],
  profileTabs: [
    { value: 'canvas', component: defineAsyncComponent(() => import('./Connections.vue')) },
  ],
  messages: { en, zh, fr },
})
