<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { Megaphone, Menu as MenuIcon } from 'lucide-vue-next'
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { metaQuery } from '@/api/query'
import AppSidebar from '@/components/AppSidebar.vue'
import PluginSlot from '@/components/plugins/PluginSlot.vue'
import PreferenceMenus from '@/components/PreferenceMenus.vue'
import Dialog from '@/components/ui/Dialog.vue'
import IconButton from '@/components/ui/IconButton.vue'

const { t } = useI18n()
const route = useRoute()
const { data: meta } = useQuery(metaQuery)

const drawer = ref(false)
watch(
  () => route.path,
  () => (drawer.value = false),
)
</script>

<template>
  <div class="flex min-h-dvh">
    <aside class="border-border bg-card sticky top-0 hidden h-dvh w-60 shrink-0 border-r lg:block">
      <AppSidebar />
    </aside>
    <Dialog v-model:open="drawer" side="left" :title="t('nav.label')"><AppSidebar /></Dialog>
    <div class="flex min-w-0 flex-1 flex-col">
      <header
        class="border-border bg-background/85 sticky top-0 z-30 flex h-14 items-center gap-2 border-b px-4 backdrop-blur lg:px-8"
      >
        <IconButton class="-ml-2 lg:hidden" :label="t('nav.label')" @click="drawer = true">
          <MenuIcon />
        </IconButton>
        <h1 class="flex-1 truncate text-base font-semibold">
          {{ t(route.meta.title ?? `nav.${route.meta.nav ?? String(route.name)}`) }}
        </h1>
        <PluginSlot name="header" />
        <PreferenceMenus />
      </header>
      <p
        v-if="meta?.system.announcement"
        class="border-border bg-info/10 text-info flex items-start gap-2.5 border-b px-4 py-2.5 lg:px-8"
      >
        <Megaphone class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
        <span class="whitespace-pre-line">{{ meta.system.announcement }}</span>
      </p>
      <main class="mx-auto w-full max-w-7xl flex-1 space-y-5 px-4 py-6 lg:px-8">
        <RouterView :key="route.path" />
      </main>
    </div>
  </div>
</template>
