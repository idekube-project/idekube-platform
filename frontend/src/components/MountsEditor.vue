<script setup lang="ts">
import { Plus, X } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import type { Schemas } from '@/api/client'
import IconButton from '@/components/common/IconButton.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'

// What a workspace mounts, row by row, of the volumes it may mount.
const rows = defineModel<Schemas['Mount'][]>({ required: true })
const props = defineProps<{ volumes: Schemas['VolumeOut'][] }>()
const { t } = useI18n()

const options = (row: number) =>
  props.volumes
    .filter(
      ({ id }) => !rows.value.some(({ volume_id }, other) => other !== row && volume_id === id),
    )
    .map(({ id, name, shared }) => ({
      value: id,
      label: shared ? `${name} · ${t('volume.shared')}` : name,
    }))

function add() {
  const taken = new Set(rows.value.map(({ mount_path }) => mount_path))
  let n = 0
  while (taken.has(`/data${n || ''}`)) n++
  rows.value.push({ volume_id: '', mount_path: `/data${n || ''}`, read_only: false })
}
</script>

<template>
  <div class="space-y-2">
    <div
      v-for="(mount, row) in rows"
      :key="row"
      class="grid grid-cols-[1fr_auto] items-center gap-2 sm:grid-cols-[1fr_1fr_auto_auto]"
    >
      <OptionSelect
        v-model="mount.volume_id"
        :aria-label="t('volume.volume')"
        :placeholder="t('volume.pick')"
        :options="options(row)"
      />
      <Input
        v-model="mount.mount_path"
        required
        pattern="/\S*"
        class="order-3 font-mono sm:order-none"
        :aria-label="t('volume.mountPath')"
      />
      <label class="order-4 flex items-center gap-2 text-[13px] sm:order-none">
        <Switch v-model="mount.read_only" />{{ t('volume.readOnly') }}
      </label>
      <IconButton :label="t('form.remove')" @click="rows.splice(row, 1)"><X /></IconButton>
    </div>
    <Button v-if="volumes.length > rows.length" variant="outline" size="sm" @click="add">
      <Plus />{{ t('workspace.addVolume') }}
    </Button>
    <p v-else-if="!volumes.length" class="text-muted-foreground">
      {{ t('workspace.noVolumes') }}
    </p>
  </div>
</template>
