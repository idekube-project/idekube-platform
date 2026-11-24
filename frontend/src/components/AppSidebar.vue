<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { ChevronsUpDown, LogOut, SquareTerminal, UserRound, UserRoundPlus } from 'lucide-vue-next'
import { computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { menuGroups, pages } from '@/router'
import { accounts, activeAccount, logout, park, switchTo } from '@/api/auth'
import { metaQuery } from '@/api/query'
import Avatar from '@/components/profile/Avatar.vue'
import ModuleSlot from '@/components/ModuleSlot.vue'
import TeamSwitcher from '@/components/TeamSwitcher.vue'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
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
  menuGroups.map((group) => {
    const shown = pages.filter(
      ({ meta }) =>
        meta?.menu?.group === group &&
        (!meta.permission || can(meta.permission)) &&
        (!meta.plugin || enabled.value.some(({ name }) => name === meta.module)),
    )
    const items = [
      ...shown.filter(({ meta }) => !meta?.menu?.end),
      ...shown.filter(({ meta }) => meta?.menu?.end),
    ].map(({ name, meta }) => ({
      name: String(name),
      icon: meta!.menu!.icon,
      label: meta!.module ? `modules.${meta!.module}.nav.${String(name)}` : `nav.${String(name)}`,
    }))
    return { group, items }
  }),
)

// The other accounts signed in in this browser, to switch to.
const others = computed(() =>
  accounts.value.filter((a) => a.id !== activeAccount.value && a.refresh),
)
// Signing in as one more sets the account in use aside, to switch back to.
function addAccount() {
  park()
  router.push({ name: 'login', query: { next: route.fullPath } })
}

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
      <template v-for="{ group, items } in groups" :key="group">
        <SidebarGroup v-if="items.length" class="py-1">
          <SidebarGroupLabel v-if="group !== 'main'">{{
            t(`nav.groups.${group}`)
          }}</SidebarGroupLabel>
          <SidebarMenu>
            <SidebarMenuItem v-for="item in items" :key="item.name">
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
          <DropdownMenu>
            <DropdownMenuTrigger as-child>
              <SidebarMenuButton size="lg" class="data-[state=open]:bg-sidebar-accent">
                <Avatar :name="me?.username ?? ''" :url="me?.avatar_url" />
                <span class="grid min-w-0 flex-1 leading-tight">
                  <span class="truncate font-medium">{{ me?.display_name || me?.username }}</span>
                  <span class="text-muted-foreground truncate text-xs">@{{ me?.username }}</span>
                </span>
                <ChevronsUpDown class="text-muted-foreground ml-auto" aria-hidden="true" />
              </SidebarMenuButton>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="start" side="top" class="min-w-60">
              <DropdownMenuItem @select="router.push({ name: 'profile' })">
                <UserRound aria-hidden="true" />{{ t('nav.profile') }}
              </DropdownMenuItem>
              <DropdownMenuSeparator />
              <template v-if="others.length">
                <DropdownMenuLabel class="text-muted-foreground text-xs font-normal">
                  {{ t('auth.accounts.switch') }}
                </DropdownMenuLabel>
                <DropdownMenuItem v-for="a in others" :key="a.id" @select="switchTo(a.id)">
                  <Avatar :name="a.username" :url="a.avatar" />
                  <span class="grid min-w-0 leading-tight">
                    <span class="truncate">{{ a.name }}</span>
                    <span class="text-muted-foreground truncate text-xs">@{{ a.username }}</span>
                  </span>
                </DropdownMenuItem>
              </template>
              <DropdownMenuItem @select="addAccount">
                <UserRoundPlus aria-hidden="true" />{{ t('auth.accounts.add') }}
              </DropdownMenuItem>
              <DropdownMenuSeparator />
              <DropdownMenuItem @select="logout">
                <LogOut aria-hidden="true" />{{ t('auth.signOut') }}
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        </SidebarMenuItem>
      </SidebarMenu>
    </SidebarFooter>
    <SidebarRail />
  </Sidebar>
</template>
