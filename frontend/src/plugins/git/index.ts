import { defineAsyncComponent } from 'vue'
import { defineModule } from '@/modules/types'
import en from './messages/en'
import fr from './messages/fr'
import zh from './messages/zh'

export default defineModule({
  name: 'git',
  slots: {
    'workspace.form': defineAsyncComponent(() => import('./RepositoriesField.vue')),
    'workspace.detail': defineAsyncComponent(() => import('./Repositories.vue')),
  },
  profileTabs: [{ value: 'git', component: defineAsyncComponent(() => import('./Accounts.vue')) }],
  messages: { en, zh, fr },
})
