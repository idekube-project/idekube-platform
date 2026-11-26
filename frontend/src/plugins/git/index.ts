import { GitBranch } from 'lucide-vue-next'
import { defineAsyncComponent } from 'vue'
import { defineModule } from '@/modules/types'

export default defineModule({
  name: 'git',
  routes: [
    {
      path: 'git',
      name: 'git',
      component: () => import('./Hosts.vue'),
      meta: { menu: { group: 'integrations', icon: GitBranch }, permission: 'settings:write' },
    },
  ],
  settings: { page: 'git' },
  slots: {
    'workspace.form': defineAsyncComponent(() => import('./RepositoriesField.vue')),
    'workspace.edit': defineAsyncComponent(() => import('./Repositories.vue')),
    'workspace.detail': defineAsyncComponent(() => import('./Repositories.vue')),
  },
  profileTabs: [{ value: 'git', component: defineAsyncComponent(() => import('./Accounts.vue')) }],
})
