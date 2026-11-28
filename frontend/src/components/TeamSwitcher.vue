<script setup lang="ts">
import {
  Check,
  ChevronsUpDown,
  Globe,
  Plus,
  Settings2,
  UserRound,
  UsersRound,
} from 'lucide-vue-next'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import TeamPicker, { type TeamPickerItem } from '@/components/common/TeamPicker.vue'
import { SidebarMenuButton } from '@/components/ui/sidebar'
import { useMe } from '@/composables/me'
import { ALL, useTeam, useTeamSearch } from '@/composables/team'

const { t } = useI18n()
const router = useRouter()
const { can } = useMe()
const { current, select, overseer, everyone } = useTeam()
const { search, items: searchedTeams, hasMore, loading, loadMore } = useTeamSearch()

const label = (team: { personal: boolean; name: string }) =>
  team.personal ? t('team.personal') : team.name

const toItem = (team: { id: string; name: string; personal: boolean }): TeamPickerItem => ({
  id: team.id,
  name: team.name,
  personal: team.personal,
  label: label(team),
})

const pickerItems = computed<TeamPickerItem[]>(() => searchedTeams.value.map(toItem))
const selectedItem = computed(() => (current.value ? toItem(current.value) : undefined))

const hasFooter = computed(
  () => overseer.value || !!(current.value && !everyone.value) || can('team:create'),
)

function chooseAll(close: () => void) {
  select(ALL)
  close()
}

function openSettings(close: () => void) {
  if (!current.value) return
  router.push({ name: 'team', params: { id: current.value.id } })
  close()
}

function openCreate(close: () => void) {
  router.push({ name: 'team-new' })
  close()
}
</script>

<template>
  <TeamPicker
    :teams="pickerItems"
    :selected-id="everyone ? '' : current?.id"
    :selected-item="everyone ? undefined : selectedItem"
    :aria-label="t('team.switch')"
    align="start"
    content-class="w-64"
    server-search
    :loading
    :has-more
    @select="select"
    @search="(q) => (search = q)"
    @load-more="loadMore"
  >
    <template #trigger>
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
    </template>
    <template v-if="hasFooter" #footer="{ close }">
      <button
        v-if="overseer"
        type="button"
        class="hover:bg-accent hover:text-accent-foreground flex w-full items-center gap-2 rounded-sm px-2 py-1.5 text-left text-sm transition-colors outline-none"
        @click="chooseAll(close)"
      >
        <Globe class="text-muted-foreground size-4 shrink-0" aria-hidden="true" />
        <span class="min-w-0 flex-1 truncate">{{ t('team.all') }}</span>
        <Check v-if="everyone" class="text-primary size-4 shrink-0" aria-hidden="true" />
      </button>
      <button
        v-if="current && !everyone"
        type="button"
        class="hover:bg-accent hover:text-accent-foreground flex w-full items-center gap-2 rounded-sm px-2 py-1.5 text-left text-sm transition-colors outline-none"
        @click="openSettings(close)"
      >
        <Settings2 class="text-muted-foreground size-4 shrink-0" aria-hidden="true" />
        <span class="min-w-0 flex-1 truncate">{{ t('team.manage') }}</span>
      </button>
      <button
        v-if="can('team:create')"
        type="button"
        class="hover:bg-accent hover:text-accent-foreground flex w-full items-center gap-2 rounded-sm px-2 py-1.5 text-left text-sm transition-colors outline-none"
        @click="openCreate(close)"
      >
        <Plus class="text-muted-foreground size-4 shrink-0" aria-hidden="true" />
        <span class="min-w-0 flex-1 truncate">{{ t('team.create') }}</span>
      </button>
    </template>
  </TeamPicker>
</template>
