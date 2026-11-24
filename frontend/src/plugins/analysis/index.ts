import { ChartLine } from 'lucide-vue-next'
import { defineModule } from '@/modules/types'
import en from './messages/en'
import fr from './messages/fr'
import zh from './messages/zh'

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
  messages: { en, zh, fr },
})
