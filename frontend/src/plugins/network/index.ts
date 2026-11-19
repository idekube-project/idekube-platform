import { Network } from 'lucide-vue-next'
import { defineAsyncComponent } from 'vue'
import { definePlugin } from '../types'
import en from './messages/en'
import fr from './messages/fr'
import zh from './messages/zh'

export default definePlugin({
  name: 'network',
  routes: [
    {
      path: 'network',
      name: 'network',
      component: () => import('./Rules.vue'),
      meta: { permission: 'settings:write' },
    },
  ],
  nav: [{ route: 'network', icon: Network, group: 'admin', permission: 'settings:write' }],
  slots: {
    'workspace.detail': defineAsyncComponent(() => import('./WorkspaceNetwork.vue')),
  },
  messages: { en, zh, fr },
})
