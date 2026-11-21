import { Boxes } from 'lucide-vue-next'
import { defineAsyncComponent } from 'vue'
import { defineModule } from '@/modules/types'
import en from './messages/en'
import fr from './messages/fr'
import zh from './messages/zh'

export default defineModule({
  name: 'cluster',
  routes: [
    {
      path: 'clusters',
      name: 'clusters',
      component: () => import('./Clusters.vue'),
      meta: { menu: { group: 'main', icon: Boxes } },
    },
    {
      path: 'clusters/new',
      name: 'cluster-new',
      component: () => import('./ClusterEdit.vue'),
      meta: { nav: 'clusters' },
    },
    {
      path: 'clusters/:id/edit',
      name: 'cluster-edit',
      component: () => import('./ClusterEdit.vue'),
      meta: { nav: 'clusters' },
    },
  ],
  slots: {
    'workspace.badge': defineAsyncComponent(() => import('./NodeBadge.vue')),
    'workspace.detail': defineAsyncComponent(() => import('./NodeSection.vue')),
  },
  settings: { group: 'resources' },
  messages: { en, zh, fr },
})
