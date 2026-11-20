<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { ChevronsUpDown, LogOut, SquareTerminal, UserRound } from 'lucide-vue-next'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { pages } from '@/router'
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

// The pages the sidebar lists, by group: the platform's, then those of the
// plugins that are on, then those that stay at the end; each to whoever
// holds the permission its route asks for.
const groups = computed(() =>
  (['main', 'admin'] as const).map((group) => {
    const shown = pages.filter(
      ({ meta }) =>
        meta?.menu?.group === group &&
        (!meta.permission || can(meta.permission)) &&
        (!meta.plugin || enabled.value.some(({ name }) => name === meta.plugin)),
    )
    return [
      ...shown.filter(({ meta }) => !meta?.menu?.end),
      ...shown.filter(({ meta }) => meta?.menu?.end),
    ].map(({ name, meta }) => ({
      name: String(name),
      icon: meta!.menu!.icon,
      label: meta!.plugin ? `plugins.${meta!.plugin}.nav.${String(name)}` : `nav.${String(name)}`,
    }))
  }),
)

const userItems = computed(() => [
  { label: t('nav.profile'), icon: UserRound, select: () => router.push({ name: 'profile' }) },
  { label: t('auth.signOut'), icon: LogOut, select: logout },
])
</script>

<template>
  <div class="flex h-full flex-col">
    <RouterLink :to="{ name: 'workspaces' }" class="flex h-14 items-center gap-2.5 px-4">
      <span
        class="bg-primary text-primary-foreground flex size-7 items-center justify-center rounded-lg"
      >
        <SquareTerminal class="size-4" aria-hidden="true" />
      </span>
      <span class="truncate font-semibold">{{ meta?.system.site_name }}</span>
    </RouterLink>
    <div class="px-2 pb-1"><TeamSwitcher /></div>
    <nav class="flex-1 overflow-y-auto px-2 py-2" :aria-label="t('nav.label')">
      <template v-for="(group, index) in groups" :key="index">
        <p
          v-if="index && group.length"
          class="text-muted-foreground px-2.5 pt-5 pb-1.5 text-xs font-medium"
        >
          {{ t('nav.admin') }}
        </p>
        <RouterLink
          v-for="item in group"
          :key="item.name"
          :to="{ name: item.name }"
          class="text-muted-foreground hover:bg-accent hover:text-foreground flex h-9 items-center gap-2.5 rounded-md px-2.5"
          :class="
            (route.meta.nav ?? route.name) === item.name &&
            '!bg-primary/10 !text-primary font-medium'
          "
        >
          <component :is="item.icon" class="size-4" aria-hidden="true" />
          {{ t(item.label) }}
        </RouterLink>
      </template>
    </nav>
    <div class="border-border flex items-center gap-1 border-t p-2">
      <Menu :items="userItems" align="start">
        <button
          class="hover:bg-accent flex h-10 min-w-0 flex-1 items-center gap-2.5 rounded-md px-2 text-left"
        >
          <Avatar :name="me?.username ?? ''" :url="me?.avatar_url" />
          <span class="min-w-0 flex-1 truncate font-medium">
            {{ me?.display_name || me?.username }}
          </span>
          <ChevronsUpDown class="text-muted-foreground size-4 shrink-0" aria-hidden="true" />
        </button>
      </Menu>
    </div>
  </div>
</template>
