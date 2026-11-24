<script setup lang="ts">
import { queriesOf } from '@/api/query'
import { useQuery, useQueryClient } from '@tanstack/vue-query'
import { ConfigProvider } from 'reka-ui'
import { watch, watchEffect } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { remember, signedIn } from './api/auth'
import { api } from './api/client'
import { meQuery, metaQuery } from './api/query'
import ConfirmDialog from './components/common/ConfirmDialog.vue'
import ReauthDialog from './components/common/ReauthDialog.vue'
import { Toaster } from './components/ui/sonner'
import { TooltipProvider } from './components/ui/tooltip'
import { useModules } from './composables/modules'
import { dark, paint, theme } from './composables/theme'
import { locale } from './i18n'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const queryClient = useQueryClient()
const { data: meta } = useQuery(metaQuery)

watchEffect(() => {
  if (meta.value) document.title = meta.value.system.site_name
})

// Until the platform says how, the pages keep what public/theme.js painted.
const { enabled, told } = useModules()
watchEffect(() => {
  if (!meta.value) return
  const by = enabled.value.map((m) => m.paint?.(told(m.name) as never)).find(Boolean)
  paint(by, dark.value)
})

// What reaches people outside of the platform, e.g. an email, is written in
// the language their browser last read it in.
const { data: me } = useQuery({ ...meQuery, enabled: signedIn })
watch([() => me.value?.locale, locale], async ([remembered, reading]) => {
  if (remembered === undefined || remembered === reading || me.value?.impersonator) return
  const { data } = await api.PATCH('/v1/users/me', { body: { locale: reading } })
  if (data) queryClient.setQueryData(meQuery.queryKey, data)
})

// The browser keeps the accounts it is signed in as, to switch among them.
watch(me, (value) => value && remember(value))

watch(signedIn, (value) => {
  if (value) return
  const meta = queriesOf('meta')
  queryClient.removeQueries({ predicate: (query) => !meta.predicate(query) })
  if (!route.meta.public) router.replace({ name: 'login', query: { next: route.fullPath } })
})
</script>

<template>
  <ConfigProvider>
    <TooltipProvider :delay-duration="300">
      <RouterView />
      <ConfirmDialog />
      <ReauthDialog />
      <Toaster
        :theme="theme"
        close-button
        :close-button-aria-label="t('common.close')"
        :container-aria-label="t('common.notification')"
      />
    </TooltipProvider>
  </ConfigProvider>
</template>
