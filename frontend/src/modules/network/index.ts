import { Network } from 'lucide-vue-next'
import { defineAsyncComponent } from 'vue'
import { defineModule } from '@/modules/types'
import en from './messages/en'
import fr from './messages/fr'
import zh from './messages/zh'

export default defineModule({
  name: 'network',
  routes: [
    {
      path: 'network',
      name: 'network',
      component: () => import('./Rules.vue'),
      meta: { menu: { group: 'operations', icon: Network }, permission: 'settings:write' },
    },
  ],
  slots: {
    'workspace.detail': defineAsyncComponent(() => import('./WorkspaceNetwork.vue')),
  },
  settings: { page: 'network' },
  messages: { en, zh, fr },
})
