import { Boxes } from 'lucide-vue-next'
import { defineAsyncComponent } from 'vue'
import { definePlugin } from '../types'
import en from './messages/en'
import fr from './messages/fr'
import zh from './messages/zh'

export default definePlugin({
  name: 'cluster',
  routes: [
    {
      path: 'clusters',
      name: 'clusters',
      component: () => import('./Clusters.vue'),
      meta: { menu: { group: 'main', icon: Boxes } },
    },
    { path: 'clusters/new', name: 'cluster-new', component: () => import('./ClusterNew.vue') },
  ],
  slots: {
    'workspace.badge': defineAsyncComponent(() => import('./NodeBadge.vue')),
    'workspace.detail': defineAsyncComponent(() => import('./NodeSection.vue')),
  },
  settings: { group: 'resources' },
  messages: { en, zh, fr },
})
