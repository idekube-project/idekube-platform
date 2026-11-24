import { DatabaseBackup } from 'lucide-vue-next'
import { defineModule } from '@/modules/types'
import en from './messages/en'
import fr from './messages/fr'
import zh from './messages/zh'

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
  settings: { group: 'infrastructure' },
  messages: { en, zh, fr },
})
