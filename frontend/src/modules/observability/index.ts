import { Activity } from 'lucide-vue-next'
import { defineAsyncComponent } from 'vue'
import { defineModule } from '@/modules/types'

export default defineModule({
  name: 'observability',
  routes: [
    {
      path: 'usage',
      name: 'usage',
      component: () => import('./Usage.vue'),
      meta: { menu: { group: 'operations', icon: Activity }, permission: 'worker:read' },
    },
  ],
  slots: {
    'workspace.detail': defineAsyncComponent(() => import('./WorkspaceUsage.vue')),
  },
  settings: { group: 'infrastructure', icon: Activity },
})
