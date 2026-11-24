import { Palette } from 'lucide-vue-next'
import { defineAsyncComponent } from 'vue'
import { defineModule } from '@/modules/types'
import { paint, type Brand } from './brand'
import en from './messages/en'
import fr from './messages/fr'
import zh from './messages/zh'

export default defineModule({
  name: 'branding',
  routes: [
    {
      path: 'branding',
      name: 'branding',
      component: () => import('./Branding.vue'),
      meta: { menu: { group: 'platform', icon: Palette }, permission: 'settings:write' },
    },
  ],
  slots: { logo: defineAsyncComponent(() => import('./Logo.vue')) },
  paint: (told: Brand | undefined) => paint(told),
  settings: { page: 'branding' },
  messages: { en, zh, fr },
})
