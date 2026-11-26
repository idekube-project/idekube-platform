import { DatabaseBackup } from 'lucide-vue-next'
import { defineModule } from '@/modules/types'

export default defineModule({
  name: 'backup',
  routes: [
    {
      path: 'backups',
      name: 'backups',
      component: () => import('./Backups.vue'),
      meta: {
        menu: { group: 'operations', icon: DatabaseBackup, end: true },
        permission: 'backup:manage',
      },
    },
  ],
  settings: { group: 'infrastructure', icon: DatabaseBackup },
})
