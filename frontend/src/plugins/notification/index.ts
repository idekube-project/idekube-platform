import { Megaphone } from 'lucide-vue-next'
import { defineAsyncComponent } from 'vue'
import { definePlugin } from '../types'
import en from './messages/en'
import fr from './messages/fr'
import zh from './messages/zh'

export default definePlugin({
  name: 'notification',
  routes: [
    { path: 'notifications', name: 'notifications', component: () => import('./Inbox.vue') },
    {
      path: 'announcements',
      name: 'announcements',
      component: () => import('./Announcements.vue'),
      meta: { permission: 'notification:send' },
    },
  ],
  nav: [
    { route: 'announcements', icon: Megaphone, group: 'admin', permission: 'notification:send' },
  ],
  slots: { header: defineAsyncComponent(() => import('./Bell.vue')) },
  profileTabs: [
    { value: 'notifications', component: defineAsyncComponent(() => import('./Preferences.vue')) },
  ],
  messages: { en, zh, fr },
})
