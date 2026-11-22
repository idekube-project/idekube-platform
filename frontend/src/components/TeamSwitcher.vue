<script setup lang="ts">
import { ChevronsUpDown, Globe, Plus, Settings2, UserRound, UsersRound } from 'lucide-vue-next'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import ActionMenu, { type MenuItem } from '@/components/common/ActionMenu.vue'
import { SidebarMenuButton } from '@/components/ui/sidebar'
import { useMe } from '@/composables/me'
import { ALL, useTeam } from '@/composables/team'

const { t } = useI18n()
const router = useRouter()
const { can } = useMe()
const { teams, current, select, overseer, everyone } = useTeam()

const label = (team: { personal: boolean; name: string }) =>
  team.personal ? t('team.personal') : team.name

const items = computed<MenuItem[]>(() => [
  ...(teams.value ?? []).map((team) => ({
    label: label(team),
    icon: team.personal ? UserRound : UsersRound,
    checked: !everyone.value && team.id === current.value?.id,
    select: () => select(team.id),
  })),
  // Every team's resources at once, for those who oversee them all.
  ...(overseer.value
    ? [{ label: t('team.all'), icon: Globe, checked: everyone.value, select: () => select(ALL) }]
    : []),
  ...(current.value && !everyone.value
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
  <ActionMenu :items align="start">
    <SidebarMenuButton :aria-label="t('team.switch')" :tooltip="t('team.switch')" class="border">
      <component
        :is="everyone ? Globe : current?.personal ? UserRound : UsersRound"
        aria-hidden="true"
      />
      <span class="min-w-0 flex-1 truncate font-medium">{{
        everyone ? t('team.all') : current && label(current)
      }}</span>
      <ChevronsUpDown class="text-muted-foreground ml-auto" aria-hidden="true" />
    </SidebarMenuButton>
  </ActionMenu>
</template>
