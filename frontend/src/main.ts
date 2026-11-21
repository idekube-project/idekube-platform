import { VueQueryPlugin } from '@tanstack/vue-query'
import { createApp } from 'vue'
import { queryClient } from './api/query'
import App from './App.vue'
import './composables/theme'
import { i18n } from './i18n'
import { modules } from './modules'
import { router } from './router'
import './styles/main.css'

// A module's messages live under modules.<name>; its errors and the phases
// of what it runs join the platform's, which name them by code, and what it
// has people told of the platform's notices, under its name.
for (const { name, messages } of modules) {
  for (const [locale, own] of Object.entries(messages ?? {})) {
    i18n.global.mergeLocaleMessage(locale, {
      modules: { [name]: own },
      errors: own.errors ?? {},
      phase: own.phase ?? {},
      notices: own.notices ? { [name]: own.notices } : {},
    })
  }
}

createApp(App).use(VueQueryPlugin, { queryClient }).use(i18n).use(router).mount('#app')
