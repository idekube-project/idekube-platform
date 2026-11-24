<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { Megaphone } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { metaQuery } from '@/api/query'
import AppSidebar from '@/components/AppSidebar.vue'
import ImpersonationBanner from '@/components/ImpersonationBanner.vue'
import ModuleSlot from '@/components/ModuleSlot.vue'
import PreferenceMenus from '@/components/PreferenceMenus.vue'
import { Separator } from '@/components/ui/separator'
import { SidebarInset, SidebarProvider, SidebarTrigger } from '@/components/ui/sidebar'

const { t } = useI18n()
const route = useRoute()
const { data: meta } = useQuery(metaQuery)
</script>

<template>
  <SidebarProvider>
    <AppSidebar />
    <!-- What a module puts behind every page, e.g. a photograph. -->
    <SidebarInset class="isolate min-w-0">
      <div
        class="pointer-events-none fixed inset-0 -z-10 bg-[image:var(--app-backdrop,none)] bg-cover bg-center"
        aria-hidden="true"
      />
      <header
        class="bg-background/85 dark:bg-sidebar/85 sticky top-0 z-30 flex h-14 items-center gap-2 border-b px-4 backdrop-blur lg:px-6"
      >
        <SidebarTrigger class="-ml-1" />
        <Separator orientation="vertical" class="mr-1 data-[orientation=vertical]:h-4" />
        <h1 class="flex-1 truncate text-base font-semibold">
          {{ t(route.meta.title ?? `nav.${route.meta.nav ?? String(route.name)}`) }}
        </h1>
        <ModuleSlot name="header" />
        <PreferenceMenus />
      </header>
      <ImpersonationBanner />
      <p
        v-if="meta?.system.announcement"
        class="bg-info/10 text-info flex items-start gap-2.5 border-b px-4 py-2.5 lg:px-6"
      >
        <Megaphone class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
        <span class="whitespace-pre-line">{{ meta.system.announcement }}</span>
      </p>
      <div class="mx-auto w-full max-w-7xl flex-1 space-y-5 px-4 py-6 lg:px-8">
        <p v-if="route.meta.hint" class="text-muted-foreground -mt-1 max-w-3xl text-sm">
          {{ t(route.meta.hint) }}
        </p>
        <RouterView :key="route.path" />
      </div>
    </SidebarInset>
  </SidebarProvider>
</template>
