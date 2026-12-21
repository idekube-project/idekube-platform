<script setup lang="ts">
import { CircleAlert, Plus, X } from 'lucide-vue-next'
import { computed, shallowReactive, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink } from 'vue-router'
import type { Schemas } from '@/api/client'
import { useMe } from '@/composables/me'
import { useTeamRoles } from '@/composables/team'
import { sharedAccess } from '@/composables/volumes'
import { Badge } from '@/components/ui/badge'
import IconButton from '@/components/common/IconButton.vue'
import SearchSelect from '@/components/common/SearchSelect.vue'
import { Button } from '@/components/ui/button'
import CheckedInput from '@/components/common/CheckedInput.vue'
import { diagnosticText } from '@/i18n/errors'
import { mountable } from '@/lib/volumes'
import { rules } from '@/lib/rules'
import { Switch } from '@/components/ui/switch'

type Volume = Schemas['VolumeOut']

// What a workspace mounts, row by row, of the volumes it may mount: those
// of its team, and those shared with it (read-only, read-write, or clone).
const rows = defineModel<Schemas['Mount'][]>({ required: true })
const props = defineProps<{
  volumes: Volume[]
  workspace?: string
  team?: string
  worker?: string | null
  showErrors?: boolean
  serverSearch?: boolean
  hasMore?: boolean
  loading?: boolean
  error?: unknown
}>()
const emit = defineEmits<{
  search: [query: string]
  loadMore: []
  retry: []
}>()

const { t } = useI18n()
const { me, can } = useMe()
const { roleOf } = useTeamRoles()

// Retain previously seen volumes for the current (team, worker) filter so
// searching in one row never clears labels for volumes picked in other rows,
// while switching teams or workers evicts volumes from the previous scope.
const known = shallowReactive(new Map<string, Volume>())
watch(
  [() => props.team, () => props.worker ?? '', () => props.volumes] as const,
  ([team, worker, list], prev) => {
    if (team !== prev?.[0] || worker !== prev?.[1]) known.clear()
    for (const volume of list) known.set(volume.id, volume)
  },
  { immediate: true },
)

const volumeOf = (id: string) => props.volumes.find((v) => v.id === id) ?? known.get(id)

const accessCtx = computed(() => ({
  userId: me.value?.id,
  teamRole: roleOf(props.team),
  manageAll: can('storage:manage') || can('team:manage'),
}))

const accessOf = (id: string) => {
  const volume = volumeOf(id)
  return volume ? sharedAccess(volume, props.team, accessCtx.value) : undefined
}
const readOnly = (id: string) => accessOf(id) === 'ro'
const cloneOnMount = (id: string) => accessOf(id) === 'clone'

function chooseVolume(row: Schemas['Mount'], volumeId: string) {
  row.volume_id = volumeId
  if (readOnly(volumeId)) row.read_only = true
  if (cloneOnMount(volumeId)) row.sub_path = ''
}

const labelOf = (volume?: Volume) => {
  if (!volume) return ''
  const access = sharedAccess(volume, props.team, accessCtx.value)
  return [
    volume.name,
    volume.team_id !== props.team && props.team ? volume.team_name : '',
    access === 'clone' ? t('volume.share.cloneBadge') : volume.shared ? t('volume.shared') : '',
  ]
    .filter(Boolean)
    .join(' · ')
}

const choices = computed(() =>
  props.volumes.filter((volume) =>
    mountable(
      volume,
      props.workspace,
      props.worker,
      sharedAccess(volume, props.team, accessCtx.value),
    ),
  ),
)

const options = (row: number) =>
  choices.value
    .filter(
      (volume) =>
        volume.shared ||
        !rows.value.some(({ volume_id }, other) => other !== row && volume_id === volume.id),
    )
    .map((volume) => ({
      value: volume.id,
      label: labelOf(volume),
    }))

const canAdd = computed(
  () =>
    rows.value.length < 16 &&
    (!!props.hasMore ||
      choices.value.some(
        (volume) => volume.shared || !rows.value.some((row) => row.volume_id === volume.id),
      )),
)

function add() {
  const taken = new Set(rows.value.map(({ mount_path }) => mount_path))
  let n = 0
  while (taken.has(`/data${n || ''}`)) n++
  rows.value.push({ volume_id: '', mount_path: `/data${n || ''}`, sub_path: '', read_only: false })
}
</script>

<template>
  <div class="space-y-2">
    <div v-for="(mount, row) in rows" :key="row" class="space-y-1">
      <div
        class="grid grid-cols-[1fr_auto] items-start gap-2 sm:grid-cols-[1.2fr_1fr_1fr_auto_auto]"
      >
        <SearchSelect
          :model-value="mount.volume_id"
          :aria-label="t('volume.volume')"
          :placeholder="t('volume.pick')"
          :search-placeholder="t('volume.search')"
          :selected-label="labelOf(volumeOf(mount.volume_id))"
          :options="options(row)"
          :server-search
          :has-more
          :loading
          :error
          @update:model-value="chooseVolume(mount, $event)"
          @search="(q) => emit('search', q)"
          @load-more="emit('loadMore')"
          @retry="emit('retry')"
        />
        <div class="order-3 space-y-1 sm:order-none">
          <CheckedInput
            v-model="mount.mount_path"
            required
            :rule="rules.absolutePath"
            class="font-mono"
            :aria-label="t('volume.mountPath')"
          />
        </div>
        <div class="order-4 space-y-1 sm:order-none">
          <CheckedInput
            v-model="mount.sub_path"
            :rule="rules.subPath"
            :disabled="cloneOnMount(mount.volume_id)"
            :placeholder="t('volume.subPathPlaceholder')"
            class="font-mono"
            :aria-label="t('volume.subPath')"
          />
        </div>
        <label class="order-5 flex h-9 items-center gap-2 text-[13px] sm:order-none">
          <Switch v-model="mount.read_only" :disabled="readOnly(mount.volume_id)" />{{
            t('volume.readOnly')
          }}
        </label>
        <IconButton class="h-9" :label="t('form.remove')" @click="rows.splice(row, 1)"
          ><X
        /></IconButton>
      </div>
      <p v-if="showErrors && !mount.volume_id" role="alert" class="text-destructive text-xs">
        {{ t('volume.pickRequired') }}
      </p>
      <div
        v-if="cloneOnMount(mount.volume_id)"
        class="text-muted-foreground flex flex-wrap items-center gap-2 text-xs"
      >
        <Badge variant="muted">{{ t('volume.share.cloneBadge') }}</Badge>
        <span>{{ t('volume.share.cloneHint') }} {{ t('volume.subPathCloneDisabled') }}</span>
      </div>
    </div>
    <div
      v-if="error && !loading"
      role="alert"
      class="border-destructive/30 bg-destructive/10 text-destructive flex flex-wrap items-center gap-2 rounded-lg border px-3 py-2 text-sm"
    >
      <CircleAlert class="size-4 shrink-0" aria-hidden="true" />
      <span class="min-w-0 flex-1">{{ diagnosticText(error) }}</span>
      <Button type="button" variant="outline" size="sm" @click="emit('retry')">
        {{ t('common.retry') }}
      </Button>
    </div>
    <Button v-if="canAdd" type="button" variant="outline" size="sm" @click="add">
      <Plus />{{ t('workspace.addVolume') }}
    </Button>
    <div
      v-else-if="!choices.length && !loading && !hasMore && !error && !rows.length"
      class="flex flex-wrap items-center justify-between gap-2 text-sm"
    >
      <p class="text-muted-foreground">{{ t('workspace.noVolumes') }}</p>
      <Button variant="outline" size="sm" :as="RouterLink" :to="{ name: 'volume-new' }">
        <Plus />{{ t('volume.create') }}
      </Button>
    </div>
  </div>
</template>
