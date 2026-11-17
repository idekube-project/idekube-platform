<script setup lang="ts">
import { useQuery, useQueryClient } from '@tanstack/vue-query'
import { ConfigProvider, TooltipProvider } from 'reka-ui'
import { watch, watchEffect } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { signedIn } from './api/auth'
import { metaQuery } from './api/query'
import ConfirmDialog from './components/ui/ConfirmDialog.vue'
import Toaster from './components/ui/Toaster.vue'

const route = useRoute()
const router = useRouter()
const queryClient = useQueryClient()
const { data: meta } = useQuery(metaQuery)

watchEffect(() => {
  if (meta.value) document.title = meta.value.site_name
})

watch(signedIn, (value) => {
  if (value) return
  queryClient.removeQueries({ predicate: ({ queryKey }) => queryKey[0] !== 'meta' })
  if (!route.meta.public) router.replace({ name: 'login', query: { next: route.fullPath } })
})
</script>

<template>
  <ConfigProvider>
    <TooltipProvider :delay-duration="300">
      <RouterView />
      <ConfirmDialog />
      <Toaster />
    </TooltipProvider>
  </ConfigProvider>
</template>
