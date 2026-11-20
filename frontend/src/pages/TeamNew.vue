<script setup lang="ts">
import { nextTick, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { api, unwrap } from '@/api/client'
import FormPage from '@/components/FormPage.vue'
import FormSection from '@/components/FormSection.vue'
import FormField from '@/components/common/FormField.vue'
import { Input } from '@/components/ui/input'
import { useAction } from '@/composables/action'
import { useTeam } from '@/composables/team'

const { t } = useI18n()
const router = useRouter()
const { select } = useTeam()
const draft = reactive({ name: '', description: '' })
const saved = ref(false)

const create = useAction(() => unwrap(api.POST('/v1/teams', { body: draft })), {
  invalidate: ['teams'],
  success: () => t('team.created', { name: draft.name }),
})
async function submit() {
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
    @submit="submit"
  >
    <FormSection :title="t('form.basics')" :hint="t('team.createHint')">
      <FormField :label="t('common.name')">
        <Input v-model="draft.name" required maxlength="128" autocomplete="off" />
      </FormField>
      <FormField :label="t('common.description')" :hint="t('form.optional')">
        <Input v-model="draft.description" maxlength="1024" autocomplete="off" />
      </FormField>
    </FormSection>
  </FormPage>
</template>
