import { Megaphone } from 'lucide-vue-next'
import { defineAsyncComponent } from 'vue'
import { defineModule } from '@/modules/types'
import en from './messages/en'
import fr from './messages/fr'
import zh from './messages/zh'

export default defineModule({
  name: 'notification',
  routes: [
    { path: 'notifications', name: 'notifications', component: () => import('./Inbox.vue') },
    {
      path: 'announcements',
      name: 'announcements',
      component: () => import('./Announcements.vue'),
      meta: { menu: { group: 'people', icon: Megaphone }, permission: 'notification:send' },
    },
  ],
  slots: { header: defineAsyncComponent(() => import('./Bell.vue')) },
  profileTabs: [
    { value: 'notifications', component: defineAsyncComponent(() => import('./Preferences.vue')) },
  ],
  settings: { group: 'general' },
  messages: { en, zh, fr },
})
