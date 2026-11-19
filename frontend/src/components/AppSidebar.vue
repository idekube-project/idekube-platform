<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import {
  Box,
  ChevronsUpDown,
  HardDrive,
  ListChecks,
  LayoutTemplate,
  LogOut,
  Puzzle,
  ScrollText,
  Server,
  ShieldCheck,
  Settings,
  SquareTerminal,
  UserRound,
  Users,
  UsersRound,
} from 'lucide-vue-next'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { logout } from '@/api/auth'
import { metaQuery } from '@/api/query'
import Avatar from '@/components/profile/Avatar.vue'
import TeamSwitcher from '@/components/TeamSwitcher.vue'
import Menu from '@/components/ui/Menu.vue'
import { useMe } from '@/composables/me'
import { usePlugins } from '@/composables/plugins'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const { me, can } = useMe()
const { data: meta } = useQuery(metaQuery)
const { enabled } = usePlugins()

// The items of a group: the platform's, then those of the plugins that are on.
const items = (group: 'main' | 'admin') =>
  enabled.value.flatMap(({ name, nav }) =>
    (nav ?? [])
      .filter((item) => item.group === group)
      .map((item) => ({
        name: item.route,
        label: `plugins.${name}.nav.${item.route}`,
        icon: item.icon,
        show: !item.permission || can(item.permission),
      })),
  )

const groups = computed(() =>
  [
    [
      { name: 'workspaces', icon: Box, show: true },
      { name: 'volumes', icon: HardDrive, show: true },
      { name: 'templates', icon: LayoutTemplate, show: true },
      ...items('main'),
    ],
    [
      { name: 'users', icon: Users, show: can('user:read') },
      { name: 'teams', icon: UsersRound, show: can('team:read') },
      { name: 'roles', icon: ShieldCheck, show: can('role:read') },
      { name: 'audit', icon: ScrollText, show: can('audit:read') },
      { name: 'workers', icon: Server, show: can('worker:read') },
      { name: 'jobs', icon: ListChecks, show: can('job:read') },
      ...items('admin'),
      { name: 'plugins', icon: Puzzle, show: can('settings:read') },
      { name: 'settings', icon: Settings, show: can('settings:read') },
    ],
  ].map((group) =>
    group
      .filter((item) => item.show)
      .map((item) => ({ ...item, label: 'label' in item ? item.label : `nav.${item.name}` })),
  ),
)

const userItems = computed(() => [
  { label: t('nav.profile'), icon: UserRound, select: () => router.push({ name: 'profile' }) },
  { label: t('auth.signOut'), icon: LogOut, select: logout },
])
</script>

<template>
  <div class="flex h-full flex-col">
    <RouterLink :to="{ name: 'workspaces' }" class="flex h-14 items-center gap-2.5 px-4">
      <span class="bg-brand text-brand-fg flex size-7 items-center justify-center rounded-lg">
        <SquareTerminal class="size-4" aria-hidden="true" />
      </span>
      <span class="truncate font-semibold">{{ meta?.system.site_name }}</span>
    </RouterLink>
    <div class="px-2 pb-1"><TeamSwitcher /></div>
    <nav class="flex-1 overflow-y-auto px-2 py-2" :aria-label="t('nav.label')">
      <template v-for="(group, index) in groups" :key="index">
        <p v-if="index && group.length" class="text-subtle px-2.5 pt-5 pb-1.5 text-xs font-medium">
          {{ t('nav.admin') }}
        </p>
        <RouterLink
          v-for="item in group"
          :key="item.name"
          :to="{ name: item.name }"
          class="text-muted hover:bg-raised hover:text-fg flex h-9 items-center gap-2.5 rounded-md px-2.5"
          :class="
            (route.meta.nav ?? route.name) === item.name &&
            '!bg-brand-soft !text-brand-text font-medium'
          "
        >
          <component :is="item.icon" class="size-4" aria-hidden="true" />
          {{ t(item.label) }}
        </RouterLink>
      </template>
    </nav>
    <div class="border-line flex items-center gap-1 border-t p-2">
      <Menu :items="userItems" align="start">
        <button
          class="hover:bg-raised flex h-10 min-w-0 flex-1 items-center gap-2.5 rounded-md px-2 text-left"
        >
          <Avatar :name="me?.username ?? ''" :url="me?.avatar_url" />
          <span class="min-w-0 flex-1 truncate font-medium">
            {{ me?.display_name || me?.username }}
          </span>
          <ChevronsUpDown class="text-muted size-4 shrink-0" aria-hidden="true" />
        </button>
      </Menu>
    </div>
  </div>
</template>
