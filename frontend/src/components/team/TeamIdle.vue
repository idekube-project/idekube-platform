<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import FormField from '@/components/common/FormField.vue'
import { Button } from '@/components/ui/button'
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
  InputGroupText,
} from '@/components/ui/input-group'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { useAction } from '@/composables/action'
import { useIdleLimits } from '@/composables/team'
import { duration } from '@/lib/format'

// How long a team's workspaces may stay idle, disconnect under strict interactive
// idle detection, or run continuously before they are stopped.
const props = defineProps<{ teamId: string }>()

const { t, locale } = useI18n()
const { data: idle } = useIdleLimits(() => props.teamId)

type Num = number | null | ''
type RuntimeUnit = 'minutes' | 'hours'

const form = ref<{
  default: Num
  max: Num
  strictIdle: boolean
  disconnectMinutes: Num
  maxRuntime: Num
  maxRuntimeUnit: RuntimeUnit
}>({
  default: null,
  max: null,
  strictIdle: false,
  disconnectMinutes: null,
  maxRuntime: null,
  maxRuntimeUnit: 'hours',
})

const minutes = (seconds: number | null | undefined) => (seconds == null ? null : seconds / 60)
const toSeconds = (value: Num, factor = 60) =>
  value === null || value === '' ? null : Math.round(Number(value) * factor)
const spell = (s: number) => (s ? duration(s, locale.value) : t('team.idle.never'))

watch(
  () => idle.value?.team,
  (team) => {
    const runtimeS = team?.max_runtime_s ?? 0
    const unit: RuntimeUnit = runtimeS > 0 && runtimeS % 3600 !== 0 ? 'minutes' : 'hours'
    form.value = {
      default: minutes(team?.idle_timeout_s),
      max: minutes(team?.idle_timeout_max_s),
      strictIdle: team?.strict_idle ?? false,
      disconnectMinutes: team?.disconnect_timeout_s ? team.disconnect_timeout_s / 60 : null,
      maxRuntime: runtimeS > 0 ? runtimeS / (unit === 'hours' ? 3600 : 60) : null,
      maxRuntimeUnit: unit,
    }
  },
  { immediate: true },
)

const hasOverrides = computed(() => {
  const team = idle.value?.team
  return !!(
    team &&
    (team.idle_timeout_s != null ||
      team.idle_timeout_max_s != null ||
      team.strict_idle ||
      (team.disconnect_timeout_s ?? 0) > 0 ||
      (team.max_runtime_s ?? 0) > 0)
  )
})

const save = useAction(
  (body: Schemas['IdleLimits']) =>
    unwrap(
      api.PUT('/v1/teams/{team_id}/idle', { params: { path: { team_id: props.teamId } }, body }),
    ),
  { invalidate: ['teams', 'workspaces'], success: () => t('team.idle.saved') },
)

function submit() {
  const factor = form.value.maxRuntimeUnit === 'hours' ? 3600 : 60
  save.mutate({
    idle_timeout_s: toSeconds(form.value.default),
    idle_timeout_max_s: toSeconds(form.value.max),
    strict_idle: form.value.strictIdle,
    disconnect_timeout_s: form.value.strictIdle
      ? (toSeconds(form.value.disconnectMinutes) ?? 0)
      : 0,
    max_runtime_s: toSeconds(form.value.maxRuntime, factor) ?? 0,
  })
}

function reset() {
  save.mutate({
    idle_timeout_s: null,
    idle_timeout_max_s: null,
    strict_idle: false,
    disconnect_timeout_s: 0,
    max_runtime_s: 0,
  })
}
</script>

<template>
  <form
    v-if="idle"
    class="border-border bg-card space-y-4 rounded-xl border p-5"
    @submit.prevent="submit"
  >
    <div class="space-y-1">
      <h3 class="font-semibold">{{ t('team.idle.title') }}</h3>
      <p class="text-muted-foreground">
        {{ t('team.idle.hint') }}
        <template v-if="idle.ceiling_s">{{
          t('team.idle.ceiling', { ceiling: spell(idle.ceiling_s) })
        }}</template>
      </p>
    </div>
    <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
      <FormField
        :label="t('team.idle.default')"
        :hint="t('team.idle.platform', { value: spell(idle.platform_default_s) })"
      >
        <InputGroup>
          <InputGroupInput v-model="form.default" type="number" min="0" step="1" />
          <InputGroupAddon align="inline-end">
            <InputGroupText>{{ t('units.minutes') }}</InputGroupText>
          </InputGroupAddon>
        </InputGroup>
      </FormField>
      <FormField
        :label="t('team.idle.max')"
        :hint="t('team.idle.platform', { value: spell(idle.platform_max_s) })"
      >
        <InputGroup>
          <InputGroupInput
            v-model="form.max"
            type="number"
            :min="idle.ceiling_s ? 1 : 0"
            :max="idle.ceiling_s ? idle.ceiling_s / 60 : undefined"
            step="1"
          />
          <InputGroupAddon align="inline-end">
            <InputGroupText>{{ t('units.minutes') }}</InputGroupText>
          </InputGroupAddon>
        </InputGroup>
      </FormField>
    </div>

    <div class="border-border bg-muted/30 space-y-4 rounded-lg border p-4">
      <div class="flex items-start justify-between gap-4">
        <div class="space-y-1">
          <p class="text-sm font-medium">{{ t('team.idle.strict') }}</p>
          <p class="text-muted-foreground text-xs">{{ t('team.idle.strictHint') }}</p>
        </div>
        <Switch v-model="form.strictIdle" :aria-label="t('team.idle.strict')" />
      </div>
      <FormField
        v-if="form.strictIdle"
        :label="t('team.idle.disconnectTimeout')"
        :hint="t('team.idle.disconnectHint')"
      >
        <InputGroup>
          <InputGroupInput
            v-model="form.disconnectMinutes"
            type="number"
            min="0"
            step="1"
            :placeholder="t('team.idle.disabled')"
          />
          <InputGroupAddon align="inline-end">
            <InputGroupText>{{ t('units.minutes') }}</InputGroupText>
          </InputGroupAddon>
        </InputGroup>
      </FormField>
    </div>

    <FormField :label="t('team.idle.maxRuntime')" :hint="t('team.idle.maxRuntimeHint')">
      <InputGroup>
        <InputGroupInput
          v-model="form.maxRuntime"
          type="number"
          min="0"
          step="any"
          :placeholder="t('team.noLimit')"
        />
        <InputGroupAddon align="inline-end">
          <Select v-model="form.maxRuntimeUnit">
            <SelectTrigger
              size="sm"
              class="h-7 border-0 bg-transparent px-2 shadow-none dark:bg-transparent"
              :aria-label="t('units.of', { name: t('team.idle.maxRuntime') })"
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="minutes">{{ t('units.minutes') }}</SelectItem>
              <SelectItem value="hours">{{ t('units.hours') }}</SelectItem>
            </SelectContent>
          </Select>
        </InputGroupAddon>
      </InputGroup>
    </FormField>

    <div class="flex gap-2">
      <Button type="submit" :loading="save.isPending.value">{{ t('common.save') }}</Button>
      <Button v-if="hasOverrides" type="button" variant="outline" @click="reset">{{
        t('team.useDefault')
      }}</Button>
    </div>
  </form>
</template>
