import { VueQueryPlugin } from '@tanstack/vue-query'
import { createApp } from 'vue'
import { queryClient } from './api/query'
import App from './App.vue'
import './composables/theme'
import { i18n } from './i18n'
import { plugins } from './plugins'
import { router } from './router'
import './styles/main.css'

for (const { name, messages } of plugins) {
  for (const [locale, own] of Object.entries(messages ?? {})) {
    i18n.global.mergeLocaleMessage(locale, { plugins: { [name]: own } })
  }
}

createApp(App).use(VueQueryPlugin, { queryClient }).use(i18n).use(router).mount('#app')
