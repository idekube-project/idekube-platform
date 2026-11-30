<script setup lang="ts">
import { keepPreviousData, useQuery } from '@tanstack/vue-query'
import { refDebounced } from '@vueuse/core'
import { CircleAlert, CircleCheck, TriangleAlert } from 'lucide-vue-next'
import { computed, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { api, unwrap } from '@/api/client'
import { apiQuery, templateCheck } from '@/api/query'
import CodeEditor from '@/components/code/CodeEditor.vue'
import FormPage from '@/components/FormPage.vue'
import FormSection from '@/components/FormSection.vue'
import TeamField from '@/components/TeamField.vue'
import TemplateSummary from '@/components/TemplateSummary.vue'
import TemplateTasksEditor from '@/components/TemplateTasksEditor.vue'
import FormField from '@/components/common/FormField.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import { Switch } from '@/components/ui/switch'
import { useMe } from '@/composables/me'
import { useAction } from '@/composables/action'
import { useDraft } from '@/composables/draft'
import { useTeam } from '@/composables/team'

const { t } = useI18n()
const { can } = useMe()
const route = useRoute()
const router = useRouter()
const { current: currentTeam } = useTeam()
const id = route.params.id as string | undefined

const { data: template, error } = useQuery({
  ...apiQuery('/v1/templates/{template_id}', () => ({
    params: { path: { template_id: id ?? '' } },
  })),
  enabled: !!id,
})
const { data: language } = useQuery({
  ...apiQuery('/v1/template-language'),
  staleTime: 60_000,
})

const underReview = computed(() => template.value?.open?.status === 'pending')
const submit = ref(true)
const example = ref('')
watch(
  () => language.value?.examples[0]?.id,
  (first) => (example.value ||= first ?? ''),
  { immediate: true },
)

const { draft, dirty, settle } = useDraft(() => {
  if (id) {
    const shown = template.value?.open ?? template.value?.published
    return shown && { team_id: template.value!.team_id ?? '', global: false, source: shown.source }
  }
  const first = language.value?.examples[0]
  return (
    first &&
    currentTeam.value && { team_id: currentTeam.value.id, global: false, source: first.source }
  )
})

watch(example, (next, previous) => {
  const chosen = language.value?.examples.find(({ id }) => id === next)
  if (previous && chosen && draft.value) draft.value.source = chosen.source
})

const source = computed(() => draft.value?.source ?? '')
const checked = refDebounced(source, 400)
const { data: check } = useQuery({
  ...templateCheck(checked),
  enabled: () => !!checked.value.trim(),
  placeholderData: keepPreviousData,
})
const problems = computed(() => check.value?.problems ?? [])
const errors = computed(() => problems.value.filter(({ severity }) => severity === 'error'))
const current = computed(() => checked.value === source.value)

const editor = useTemplateRef('editor')

const save = useAction(
  async () => {
    const { team_id, global, source } = draft.value!
    const saved = id
      ? await unwrap(
          api.PUT('/v1/templates/{template_id}/draft', {
            params: { path: { template_id: id } },
            body: { source, submit: submit.value },
          }),
        )
      : await unwrap(
          api.POST('/v1/templates', {
            body: global
              ? { global, source, submit: submit.value }
              : { team_id, source, submit: submit.value },
          }),
        )
    settle()
    await router.push({ name: 'template', params: { id: saved.id } })
    return saved
  },
  {
    invalidate: ['templates'],
    success: () => t(submit.value ? 'template.submitted' : 'template.draftSaved'),
  },
)
</script>

<template>
  <FormPage
    :title="id ? t('template.editTitle', { name: template?.name ?? '' }) : t('template.create')"
    :back="id ? { name: 'template', params: { id } } : { name: 'templates' }"
    :back-label="id ? template?.name || t('nav.templates') : t('nav.templates')"
    :action="submit ? t('template.saveSubmit') : t('template.saveDraft')"
    :ready="!!draft"
    :dirty
    :loading="save.isPending.value"
    :error
    @submit="errors.length ? editor?.goto(errors[0]!.line) : save.mutate()"
  >
    <template v-if="draft">
      <p
        v-if="underReview"
        class="bg-warning/10 text-warning flex items-start gap-2.5 rounded-lg p-3"
      >
        <TriangleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
        {{ t('template.underReviewNote', { number: template?.open?.number }) }}
      </p>

      <FormSection v-if="!id" :title="t('form.basics')">
        <label v-if="can('template:manage')" class="flex items-center justify-between gap-4">
          <span>
            <span class="block text-[13px] font-medium">{{ t('template.globalLabel') }}</span>
            <span class="text-muted-foreground text-xs">{{ t('template.globalHint') }}</span>
          </span>
          <Switch v-model="draft.global" />
        </label>
        <TeamField v-if="!draft.global" v-model="draft.team_id" />
        <FormField :label="t('template.startFrom')" :hint="t('template.startFromHint')">
          <OptionSelect
            v-model="example"
            :options="
              (language?.examples ?? []).map(({ id, name }) => ({ value: id, label: name }))
            "
          />
        </FormField>
      </FormSection>

      <FormSection :title="t('template.document')" :hint="t('template.documentHint')">
        <CodeEditor
          ref="editor"
          v-model="draft.source"
          :label="t('template.document')"
          :problems="current ? problems : []"
        />
        <ul v-if="problems.length" class="space-y-1" aria-live="polite">
          <li v-for="(problem, i) in problems" :key="i">
            <button
              type="button"
              class="hover:bg-accent flex w-full items-start gap-2 rounded-md px-2 py-1 text-left"
              @click="editor?.goto(problem.line)"
            >
              <component
                :is="problem.severity === 'error' ? CircleAlert : TriangleAlert"
                class="mt-0.5 size-4 shrink-0"
                :class="problem.severity === 'error' ? 'text-destructive' : 'text-warning'"
                aria-hidden="true"
              />
              <span class="text-muted-foreground shrink-0 tabular-nums">{{
                problem.line ? t('template.line', { line: problem.line }) : '—'
              }}</span>
              <span class="min-w-0">
                <code v-if="problem.path" class="font-mono text-xs">{{ problem.path }}</code>
                {{ problem.message }}
              </span>
            </button>
          </li>
        </ul>
        <p v-else-if="check" class="text-primary flex items-center gap-2">
          <CircleCheck class="size-4" aria-hidden="true" />{{ t('template.noProblems') }}
        </p>
      </FormSection>

      <FormSection :title="t('template.tasks.title')" :hint="t('template.tasks.hint')">
        <TemplateTasksEditor v-model="draft.source" :problems="current ? problems : []" />
      </FormSection>
    </template>

    <template #aside>
      <section v-if="check?.spec" class="space-y-2">
        <h3 class="text-muted-foreground text-xs">{{ t('template.preview') }}</h3>
        <p class="font-medium">{{ check.spec.name }}</p>
        <TemplateSummary :spec="check.spec" />
      </section>
      <section v-if="language" class="space-y-2">
        <h3 class="text-muted-foreground text-xs">{{ t('template.offered') }}</h3>
        <dl class="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 text-xs">
          <dt class="text-muted-foreground">{{ t('template.accelerators') }}</dt>
          <dd>
            <span v-if="!language.accelerators.length" class="text-muted-foreground">—</span>
            <span v-for="a in language.accelerators" :key="a.name" class="block">
              <code class="font-mono">{{ a.name }}</code>
              <span v-if="a.title" class="text-muted-foreground"> · {{ a.title }}</span>
              <span v-if="a.description" class="text-muted-foreground"> — {{ a.description }}</span>
            </span>
          </dd>
          <dt class="text-muted-foreground">{{ t('template.runtimes') }}</dt>
          <dd>
            <span v-if="!language.runtimes.length" class="text-muted-foreground">—</span>
            <code v-for="r in language.runtimes" :key="r" class="block font-mono">{{ r }}</code>
          </dd>
        </dl>
      </section>
      <label v-if="draft" class="flex items-center justify-between gap-4">
        <span class="text-[13px] font-medium">{{ t('template.submitWhenSaved') }}</span>
        <Switch v-model="submit" :disabled="underReview" />
      </label>
      <p v-if="submit" class="text-muted-foreground text-xs">{{ t('template.submitHint') }}</p>
    </template>
  </FormPage>
</template>
