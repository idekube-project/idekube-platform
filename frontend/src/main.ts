import { VueQueryPlugin } from '@tanstack/vue-query'
import { createApp } from 'vue'
import { queryClient } from './api/query'
import App from './App.vue'
import './composables/theme'
import { i18n, loadLocale } from './i18n'
import { router } from './router'
import './styles/main.css'

await loadLocale()
createApp(App).use(VueQueryPlugin, { queryClient }).use(i18n).use(router).mount('#app')
