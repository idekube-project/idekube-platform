import { ChartLine } from 'lucide-vue-next'
import { defineModule } from '@/modules/types'

export default defineModule({
  name: 'analysis',
  routes: [
    {
      path: 'analysis',
      name: 'analysis',
      component: () => import('./Analysis.vue'),
      meta: { menu: { group: 'operations', icon: ChartLine }, permission: 'analysis:read' },
    },
  ],
  settings: { icon: ChartLine },
})
