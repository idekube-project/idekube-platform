<script setup lang="ts">
import { CircleAlert, HandCoins } from 'lucide-vue-next'
import { computed, nextTick, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRouter } from 'vue-router'
import { api, unwrap } from '@/api/client'
import FormPage from '@/components/FormPage.vue'
import FormSection from '@/components/FormSection.vue'
import FormField from '@/components/common/FormField.vue'
import Meter from '@/components/common/Meter.vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { useAction } from '@/composables/action'
import { useMe } from '@/composables/me'
import { useTeam, useTeamDetail } from '@/composables/team'

const { t } = useI18n()
const router = useRouter()
const { can } = useMe()
const { teams, select } = useTeam()
const personalId = computed(() => teams.value?.find((team) => team.personal)?.id)
const { data: personal } = useTeamDetail(() => personalId.value)
const limit = computed(() => personal.value?.team_limit ?? null)
const unlimited = computed(() => can('team:manage'))
const atLimit = computed(
  () => !unlimited.value && limit.value != null && limit.value.owned >= limit.value.limit,
)
const overLimit = computed(
  () => !unlimited.value && limit.value != null && limit.value.owned > limit.value.limit,
)

const draft = reactive({ name: '', description: '' })
const saved = ref(false)

const create = useAction(() => unwrap(api.POST('/v1/teams', { body: draft })), {
  invalidate: ['teams'],
  success: () => t('team.created', { name: draft.name }),
})
async function submit() {
  if (atLimit.value) return
  const team = await create.mutateAsync()
  saved.value = true
  select(team.id)
  await nextTick()
  router.push({ name: 'team', params: { id: team.id }, query: { tab: 'members' } })
}
</script>

<template>
  <FormPage
    :title="t('team.create')"
    :back="{ name: 'workspaces' }"
    :back-label="t('nav.workspaces')"
    :action="t('team.create')"
    ready
    :dirty="!saved && !!(draft.name || draft.description)"
    :loading="create.isPending.value"
    :disabled="atLimit"
    @submit="submit"
  >
    <div
      v-if="atLimit && limit"
      role="alert"
      class="bg-warning/10 text-warning flex items-start gap-2.5 rounded-xl border border-current/20 p-4 text-sm"
    >
      <CircleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
      <div class="space-y-2">
        <p>
          {{
            t(overLimit ? 'team.ownedTeamsOverLimit' : 'team.ownedTeamsAtLimit', {
              owned: limit.owned,
              limit: limit.limit,
            })
          }}
        </p>
        <Button
          v-if="personalId"
          variant="outline"
          size="sm"
          :as="RouterLink"
          :to="{
            name: 'team',
            params: { id: personalId },
            query: { tab: 'credits', ask: 'quota' },
          }"
        >
          <HandCoins />{{ t('team.requestHigherLimit') }}
        </Button>
      </div>
    </div>

    <FormSection :title="t('form.basics')" :hint="t('team.createHint')">
      <FormField :label="t('common.name')">
        <Input
          v-model="draft.name"
          required
          maxlength="128"
          autocomplete="off"
          :disabled="atLimit"
        />
      </FormField>
      <FormField :label="t('common.description')" :hint="t('form.optional')">
        <Input
          v-model="draft.description"
          maxlength="1024"
          autocomplete="off"
          :disabled="atLimit"
        />
      </FormField>
    </FormSection>

    <template v-if="limit && !unlimited" #aside>
      <div class="space-y-3">
        <Meter
          :label="t('resources.teams')"
          :used="limit.owned"
          :limit="limit.limit"
          :text="`${limit.owned} / ${limit.limit}`"
        />
        <Button
          v-if="personalId"
          variant="outline"
          size="sm"
          class="w-full"
          :as="RouterLink"
          :to="{
            name: 'team',
            params: { id: personalId },
            query: { tab: 'credits', ask: 'quota' },
          }"
        >
          <HandCoins />{{ t('team.requestHigherLimit') }}
        </Button>
      </div>
    </template>
  </FormPage>
</template>
