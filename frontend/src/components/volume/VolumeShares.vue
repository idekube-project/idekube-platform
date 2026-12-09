<script setup lang="ts">
import { X } from 'lucide-vue-next'
import { computed, reactive, shallowReactive, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import IconButton from '@/components/common/IconButton.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import TeamPicker, { type TeamPickerItem } from '@/components/common/TeamPicker.vue'
import { Button } from '@/components/ui/button'
import { useAction } from '@/composables/action'
import { useTeamSearch } from '@/composables/team'

// The teams a volume is shared with, whose members may mount it: its own team
// (exposing a private volume to other team members) or another team the sharer
// belongs to. Read-only and read-write require a shared (RWX) class;
// mount-by-clone works for any volume.
const props = defineProps<{ volume: Schemas['VolumeOut'] }>()
const { t } = useI18n()
const {
  search,
  items: sharedTeams,
  hasMore,
  loading,
  error,
  loadMore,
  refetch,
} = useTeamSearch({ kind: 'shared' })

type Access = Schemas['ShareIn']['access']
const accesses = computed(() => [
  { value: 'ro', label: t('volume.share.ro'), disabled: !props.volume.shared },
  { value: 'rw', label: t('volume.share.rw'), disabled: !props.volume.shared },
  { value: 'clone', label: t('volume.share.clone') },
])
const adding = reactive({
  team: '',
  access: (props.volume.shared ? 'ro' : 'clone') as Access,
})
watch(
  () => props.volume.shared,
  (shared) => {
    if (!shared && adding.access !== 'clone') adding.access = 'clone'
  },
)

const known = shallowReactive(new Map<string, TeamPickerItem>())
const candidates = computed<TeamPickerItem[]>(() =>
  sharedTeams.value
    .filter(
      (team) => !team.personal && !props.volume.shares.some(({ team_id }) => team_id === team.id),
    )
    .sort((a, b) => Number(b.id === props.volume.team_id) - Number(a.id === props.volume.team_id))
    .map((team) => ({
      id: team.id,
      name: team.name,
      personal: team.personal,
      label:
        team.id === props.volume.team_id
          ? t('volume.share.thisTeam', { name: team.name })
          : team.name,
    })),
)
watch(
  candidates,
  (list) => {
    for (const item of list) known.set(item.id, item)
  },
  { immediate: true },
)
const selectedCandidate = computed(() => (adding.team ? known.get(adding.team) : undefined))
const showPicker = computed(
  () => candidates.value.length > 0 || hasMore.value || !!search.value || !!error.value,
)

const path = (team: string) => ({
  params: { path: { volume_id: props.volume.id, team_id: team } },
})
const share = useAction(
  ({ team, access }: { team: string; access: Access }) =>
    unwrap(
      api.PUT('/v1/volumes/{volume_id}/shares/{team_id}', { ...path(team), body: { access } }),
    ),
  {
    invalidate: ['volumes', 'workspaces'],
    success: () => t('volume.share.saved'),
    done: () => (adding.team = ''),
  },
)
const unshare = useAction(
  (team: string) => unwrap(api.DELETE('/v1/volumes/{volume_id}/shares/{team_id}', path(team))),
  { invalidate: ['volumes', 'workspaces'], success: () => t('volume.share.removed') },
)
</script>

<template>
  <div class="space-y-3">
    <p v-if="!volume.shared" class="text-muted-foreground text-xs">
      {{ t('volume.share.rwoCloneOnly') }}
    </p>
    <ul v-if="volume.shares.length" class="border-border divide-border divide-y rounded-lg border">
      <li
        v-for="shared in volume.shares"
        :key="shared.team_id"
        class="flex items-center gap-3 px-3 py-2"
      >
        <span class="min-w-0 flex-1 truncate font-medium">
          {{
            shared.team_id === volume.team_id
              ? t('volume.share.thisTeam', { name: shared.team_name })
              : shared.team_name
          }}
        </span>
        <div class="w-44">
          <OptionSelect
            :model-value="shared.access"
            :aria-label="t('volume.share.accessOf', { team: shared.team_name })"
            :options="accesses"
            @update:model-value="
              (access) => share.mutate({ team: shared.team_id, access: access as Access })
            "
          />
        </div>
        <IconButton
          :label="t('volume.share.remove', { team: shared.team_name })"
          @click="unshare.mutate(shared.team_id)"
        >
          <X />
        </IconButton>
      </li>
    </ul>
    <div v-if="showPicker" class="flex flex-wrap items-center gap-2">
      <div class="min-w-40 flex-1">
        <TeamPicker
          :teams="candidates"
          :selected-id="adding.team"
          :selected-item="selectedCandidate"
          :aria-label="t('team.label')"
          :placeholder="t('volume.share.pick')"
          server-search
          :loading
          :has-more
          :error
          @select="(id) => (adding.team = id)"
          @search="(q) => (search = q)"
          @load-more="loadMore"
          @retry="refetch()"
        />
      </div>
      <div class="w-44">
        <OptionSelect
          v-model="adding.access"
          :aria-label="t('volume.share.access')"
          :options="accesses"
        />
      </div>
      <Button
        variant="outline"
        :disabled="!adding.team"
        :loading="share.isPending.value"
        @click="share.mutate({ team: adding.team, access: adding.access })"
        >{{ t('volume.share.add') }}</Button
      >
    </div>
  </div>
</template>
