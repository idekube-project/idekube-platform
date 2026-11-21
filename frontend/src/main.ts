import { VueQueryPlugin } from '@tanstack/vue-query'
import { createApp } from 'vue'
import { queryClient } from './api/query'
import App from './App.vue'
import './composables/theme'
import { i18n } from './i18n'
import { modules } from './modules'
import { router } from './router'
import './styles/main.css'

// A module's messages live under modules.<name>; its errors join the
// platform's, which name them by code.
for (const { name, messages } of modules) {
  for (const [locale, own] of Object.entries(messages ?? {})) {
    i18n.global.mergeLocaleMessage(locale, { modules: { [name]: own }, errors: own.errors ?? {} })
  }
}

createApp(App).use(VueQueryPlugin, { queryClient }).use(i18n).use(router).mount('#app')
