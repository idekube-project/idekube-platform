<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import FormField from '@/components/common/FormField.vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { useAction } from '@/composables/action'
import { useIdleLimits } from '@/composables/team'
import { duration } from '@/lib/format'

// How long a team's workspaces may stay idle, as its admins set it within
// the platform's ceiling; in minutes here, empty taking the platform's.
const props = defineProps<{ teamId: string }>()

const { t, locale } = useI18n()
const { data: idle } = useIdleLimits(() => props.teamId)

type Minutes = number | null | ''
const form = ref<{ default: Minutes; max: Minutes }>({ default: null, max: null })
const minutes = (seconds: number | null | undefined) => (seconds == null ? null : seconds / 60)
const seconds = (value: Minutes) => (value === null || value === '' ? null : Math.round(value * 60))
const spell = (s: number) => (s ? duration(s, locale.value) : t('team.idle.never'))

watch(
  () => idle.value?.team,
  (team) => {
    form.value = {
      default: minutes(team?.idle_timeout_s),
      max: minutes(team?.idle_timeout_max_s),
    }
  },
  { immediate: true },
)

const save = useAction(
  (body: Schemas['IdleLimits']) =>
    unwrap(
      api.PUT('/v1/teams/{team_id}/idle', { params: { path: { team_id: props.teamId } }, body }),
    ),
  { invalidate: ['teams'], success: () => t('team.idle.saved') },
)
</script>

<template>
  <form
    v-if="idle"
    class="border-border bg-card space-y-4 rounded-xl border p-5"
    @submit.prevent="
      save.mutate({ idle_timeout_s: seconds(form.default), idle_timeout_max_s: seconds(form.max) })
    "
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
    <div class="grid grid-cols-2 gap-4">
      <FormField
        :label="t('team.idle.default')"
        :hint="t('team.idle.platform', { value: spell(idle.platform_default_s) })"
      >
        <Input
          v-model="form.default"
          type="number"
          min="0"
          step="1"
          :suffix="t('common.minutes')"
        />
      </FormField>
      <FormField
        :label="t('team.idle.max')"
        :hint="t('team.idle.platform', { value: spell(idle.platform_max_s) })"
      >
        <Input
          v-model="form.max"
          type="number"
          :min="idle.ceiling_s ? 1 : 0"
          :max="idle.ceiling_s ? idle.ceiling_s / 60 : undefined"
          step="1"
          :suffix="t('common.minutes')"
        />
      </FormField>
    </div>
    <div class="flex gap-2">
      <Button type="submit" :loading="save.isPending.value">{{ t('common.save') }}</Button>
      <Button
        v-if="idle.team.idle_timeout_s != null || idle.team.idle_timeout_max_s != null"
        variant="outline"
        @click="save.mutate({ idle_timeout_s: null, idle_timeout_max_s: null })"
        >{{ t('team.useDefault') }}</Button
      >
    </div>
  </form>
</template>
