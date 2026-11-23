<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { ChevronsUpDown, LogOut, SquareTerminal, UserRound } from 'lucide-vue-next'
import { computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { pages } from '@/router'
import { logout } from '@/api/auth'
import { metaQuery } from '@/api/query'
import ActionMenu from '@/components/common/ActionMenu.vue'
import Avatar from '@/components/profile/Avatar.vue'
import ModuleSlot from '@/components/ModuleSlot.vue'
import TeamSwitcher from '@/components/TeamSwitcher.vue'
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarRail,
  useSidebar,
} from '@/components/ui/sidebar'
import { useMe } from '@/composables/me'
import { useModules } from '@/composables/modules'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const { me, can } = useMe()
const { data: meta } = useQuery(metaQuery)
const { enabled, parts } = useModules()
const { setOpenMobile } = useSidebar()

// The pages the sidebar lists, by group: the platform's, then those of the
// modules that are shown, then those that stay at the end; each to whoever
// holds the permission its route asks for.
const groups = computed(() =>
  (['main', 'admin'] as const).map((group) => {
    const shown = pages.filter(
      ({ meta }) =>
        meta?.menu?.group === group &&
        (!meta.permission || can(meta.permission)) &&
        (!meta.plugin || enabled.value.some(({ name }) => name === meta.module)),
    )
    return [
      ...shown.filter(({ meta }) => !meta?.menu?.end),
      ...shown.filter(({ meta }) => meta?.menu?.end),
    ].map(({ name, meta }) => ({
      name: String(name),
      icon: meta!.menu!.icon,
      label: meta!.module ? `modules.${meta!.module}.nav.${String(name)}` : `nav.${String(name)}`,
    }))
  }),
)

const userItems = computed(() => [
  { label: t('nav.profile'), icon: UserRound, select: () => router.push({ name: 'profile' }) },
  { label: t('auth.signOut'), icon: LogOut, select: logout },
])

// On a phone the sidebar is a sheet over the page, gone once a page is chosen.
watch(
  () => route.path,
  () => setOpenMobile(false),
)
</script>

<template>
  <Sidebar collapsible="icon" :aria-label="t('nav.label')">
    <SidebarHeader>
      <SidebarMenu>
        <SidebarMenuItem>
          <SidebarMenuButton size="lg" as-child>
            <RouterLink :to="{ name: 'workspaces' }">
              <ModuleSlot v-if="parts('logo').length" name="logo" size="sm" />
              <span
                v-else
                class="bg-primary text-primary-foreground flex aspect-square size-8 items-center justify-center rounded-lg"
              >
                <SquareTerminal class="size-4" aria-hidden="true" />
              </span>
              <span class="truncate font-semibold">{{ meta?.system.site_name }}</span>
            </RouterLink>
          </SidebarMenuButton>
        </SidebarMenuItem>
        <SidebarMenuItem><TeamSwitcher /></SidebarMenuItem>
      </SidebarMenu>
    </SidebarHeader>
    <SidebarContent>
      <template v-for="(group, index) in groups" :key="index">
        <SidebarGroup v-if="group.length">
          <SidebarGroupLabel v-if="index">{{ t('nav.admin') }}</SidebarGroupLabel>
          <SidebarMenu>
            <SidebarMenuItem v-for="item in group" :key="item.name">
              <SidebarMenuButton
                as-child
                :is-active="(route.meta.nav ?? route.name) === item.name"
                :tooltip="t(item.label)"
                class="data-[active=true]:bg-primary/10 data-[active=true]:text-primary"
              >
                <RouterLink :to="{ name: item.name }">
                  <component :is="item.icon" aria-hidden="true" />
                  <span>{{ t(item.label) }}</span>
                </RouterLink>
              </SidebarMenuButton>
            </SidebarMenuItem>
          </SidebarMenu>
        </SidebarGroup>
      </template>
    </SidebarContent>
    <SidebarFooter>
      <SidebarMenu>
        <SidebarMenuItem>
          <ActionMenu :items="userItems" align="start">
            <SidebarMenuButton size="lg">
              <Avatar :name="me?.username ?? ''" :url="me?.avatar_url" />
              <span class="min-w-0 flex-1 truncate font-medium">
                {{ me?.display_name || me?.username }}
              </span>
              <ChevronsUpDown class="text-muted-foreground ml-auto" aria-hidden="true" />
            </SidebarMenuButton>
          </ActionMenu>
        </SidebarMenuItem>
      </SidebarMenu>
    </SidebarFooter>
    <SidebarRail />
  </Sidebar>
</template>
