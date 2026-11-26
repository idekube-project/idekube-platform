import { Network } from 'lucide-vue-next'
import { defineAsyncComponent } from 'vue'
import { defineModule } from '@/modules/types'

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
    'workspace.edit': defineAsyncComponent(() => import('./WorkspaceNetwork.vue')),
    'workspace.detail': defineAsyncComponent(() => import('./WorkspaceNetwork.vue')),
  },
  settings: { page: 'network' },
})
