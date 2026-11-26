<script setup lang="ts">
import { X } from 'lucide-vue-next'
import { computed, reactive, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import IconButton from '@/components/common/IconButton.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import { Button } from '@/components/ui/button'
import { useAction } from '@/composables/action'
import { useTeam } from '@/composables/team'

// The teams a volume is shared with, whose members may mount it: its own team
// (exposing a private volume to other team members) or another team the sharer
// belongs to. Read-only and read-write require a shared (RWX) class;
// mount-by-clone works for any volume.
const props = defineProps<{ volume: Schemas['VolumeOut'] }>()
const { t } = useI18n()
const { teams } = useTeam()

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
const candidates = computed(() =>
  (teams.value ?? [])
    .filter(
      (team) => !team.personal && !props.volume.shares.some(({ team_id }) => team_id === team.id),
    )
    .sort((a, b) => Number(b.id === props.volume.team_id) - Number(a.id === props.volume.team_id))
    .map((team) => ({
      value: team.id,
      label:
        team.id === props.volume.team_id
          ? t('volume.share.thisTeam', { name: team.name })
          : team.name,
    })),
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
    <div v-if="candidates.length" class="flex flex-wrap items-center gap-2">
      <div class="min-w-40 flex-1">
        <OptionSelect
          v-model="adding.team"
          :aria-label="t('team.label')"
          :placeholder="t('volume.share.pick')"
          :options="candidates"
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
