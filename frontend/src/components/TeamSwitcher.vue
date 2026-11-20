<script setup lang="ts">
import { ChevronsUpDown, Plus, Settings2, UserRound, UsersRound } from 'lucide-vue-next'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import Menu, { type MenuItem } from '@/components/ui/Menu.vue'
import { useMe } from '@/composables/me'
import { useTeam } from '@/composables/team'

const { t } = useI18n()
const router = useRouter()
const { can } = useMe()
const { teams, current, select } = useTeam()

const label = (team: { personal: boolean; name: string }) =>
  team.personal ? t('team.personal') : team.name

const items = computed<MenuItem[]>(() => [
  ...(teams.value ?? []).map((team) => ({
    label: label(team),
    icon: team.personal ? UserRound : UsersRound,
    checked: team.id === current.value?.id,
    select: () => select(team.id),
  })),
  ...(current.value
    ? [
        {
          label: t('team.manage'),
          icon: Settings2,
          select: () => router.push({ name: 'team', params: { id: current.value!.id } }),
        },
      ]
    : []),
  ...(can('team:create')
    ? [{ label: t('team.create'), icon: Plus, select: () => router.push({ name: 'team-new' }) }]
    : []),
])
</script>

<template>
  <Menu :items align="start">
    <button
      class="border-border hover:bg-accent flex h-10 w-full items-center gap-2.5 rounded-md border px-2.5 text-left"
      :aria-label="t('team.switch')"
    >
      <component
        :is="current?.personal ? UserRound : UsersRound"
        class="text-muted-foreground size-4 shrink-0"
        aria-hidden="true"
      />
      <span class="min-w-0 flex-1 truncate font-medium">{{ current && label(current) }}</span>
      <ChevronsUpDown class="text-muted-foreground size-4 shrink-0" aria-hidden="true" />
    </button>
  </Menu>
</template>
