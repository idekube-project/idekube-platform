<script setup lang="ts">
import { useQuery, useQueryClient } from '@tanstack/vue-query'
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
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useDraft } from '@/composables/draft'
import { useMe } from '@/composables/me'
import { atLeast, useTeam } from '@/composables/team'

const { t } = useI18n()
const { can } = useMe()
const route = useRoute()
const router = useRouter()
const queryClient = useQueryClient()
const { current: currentTeam, creatable } = useTeam()
const id = route.params.id as string | undefined

const defaultTeam = computed(() =>
  atLeast(currentTeam.value?.my_role, 'member')
    ? currentTeam.value
    : (creatable.value.find((team) => team.personal) ?? creatable.value[0]),
)

const {
  data: template,
  error,
  refetch,
} = useQuery({
  ...apiQuery('/v1/templates/{template_id}', () => ({
    params: { path: { template_id: id ?? '' } },
  })),
  enabled: !!id,
})
const {
  data: language,
  error: languageError,
  refetch: refetchLanguage,
} = useQuery({
  ...apiQuery('/v1/template-language'),
  staleTime: 60_000,
})
const loadError = computed(() => error.value ?? languageError.value)
function retryLoad() {
  if (error.value) void refetch()
  if (languageError.value) void refetchLanguage()
}

const underReview = computed(() => template.value?.open?.status === 'pending')
const writable = computed(() => !id || !!template.value?.writable)
const blocked = computed(() => underReview.value || !writable.value)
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
  return (
    language.value &&
    defaultTeam.value && {
      team_id: defaultTeam.value.id,
      global: false,
      source: language.value.examples[0]?.source ?? '',
    }
  )
})

async function selectExample(next: string) {
  if (next === example.value) return
  const chosen = language.value?.examples.find(({ id }) => id === next)
  if (!chosen || !draft.value) return
  const previous = language.value?.examples.find(({ id }) => id === example.value)
  const modified = draft.value.source !== (previous?.source ?? '')
  if (modified) {
    const confirmed = await confirm({
      title: t('template.replaceExampleTitle'),
      body: t('template.replaceExampleBody'),
      action: t('template.replaceExampleAction'),
    })
    if (!confirmed) return
  }
  const wasClean = !dirty.value
  example.value = next
  draft.value.source = chosen.source
  if (wasClean) settle()
}

const source = computed(() => draft.value?.source ?? '')
const checked = refDebounced(source, 400)
const { data: check } = useQuery({
  ...templateCheck(checked),
  enabled: () => !!checked.value.trim(),
})
const current = computed(() => checked.value === source.value)
// Never show stale diagnostics or preview after the source changed or cleared.
const activeCheck = computed(() => (current.value && source.value.trim() ? check.value : undefined))
const problems = computed(() => activeCheck.value?.problems ?? [])
const errors = computed(() => problems.value.filter(({ severity }) => severity === 'error'))

const editor = useTemplateRef('editor')
const checkingBeforeSave = ref(false)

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

async function submitForm() {
  if (blocked.value || !source.value.trim()) return
  if (errors.value.length) {
    editor.value?.goto(errors.value[0]!.line)
    return
  }
  if (!current.value) {
    checkingBeforeSave.value = true
    try {
      const latest = await queryClient.fetchQuery(templateCheck(source.value))
      const latestErrors = latest.problems.filter(({ severity }) => severity === 'error')
      if (latestErrors.length) {
        editor.value?.goto(latestErrors[0]!.line)
        return
      }
    } finally {
      checkingBeforeSave.value = false
    }
  }
  save.mutate()
}
</script>

<template>
  <FormPage
    :title="id ? t('template.editTitle', { name: template?.name ?? '' }) : t('template.create')"
    :back="id ? { name: 'template', params: { id } } : { name: 'templates' }"
    :back-label="id ? template?.name || t('nav.templates') : t('nav.templates')"
    :action="submit ? t('template.saveSubmit') : t('template.saveDraft')"
    :ready="!!draft"
    :dirty
    :loading="save.isPending.value || checkingBeforeSave"
    :disabled="blocked || !source.trim()"
    :error="loadError"
    :retry="retryLoad"
    @submit="submitForm"
  >
    <template v-if="draft">
      <p
        v-if="underReview"
        role="alert"
        class="bg-warning/10 text-warning flex items-start gap-2.5 rounded-lg p-3"
      >
        <TriangleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
        {{ t('template.underReviewNote', { number: template?.open?.number }) }}
      </p>
      <p
        v-else-if="id && template && !writable"
        role="alert"
        class="bg-warning/10 text-warning flex items-start gap-2.5 rounded-lg p-3"
      >
        <TriangleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
        {{ t('template.readOnlyNote') }}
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
        <FormField
          v-if="language?.examples.length"
          :label="t('template.startFrom')"
          :hint="t('template.startFromHint')"
        >
          <OptionSelect
            :model-value="example"
            :options="
              (language?.examples ?? []).map(({ id, name }) => ({ value: id, label: name }))
            "
            @update:model-value="selectExample"
          />
        </FormField>
      </FormSection>

      <FormSection :title="t('template.document')" :hint="t('template.documentHint')">
        <CodeEditor
          ref="editor"
          v-model="draft.source"
          :label="t('template.document')"
          :problems="problems"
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
        <p v-else-if="activeCheck" class="text-primary flex items-center gap-2">
          <CircleCheck class="size-4" aria-hidden="true" />{{ t('template.noProblems') }}
        </p>
      </FormSection>

      <FormSection :title="t('template.tasks.title')" :hint="t('template.tasks.hint')">
        <TemplateTasksEditor v-model="draft.source" :problems="problems" />
      </FormSection>
    </template>

    <template #aside>
      <section v-if="activeCheck?.spec" class="space-y-2">
        <h3 class="text-muted-foreground text-xs">{{ t('template.preview') }}</h3>
        <p class="font-medium">{{ activeCheck.spec.name }}</p>
        <TemplateSummary :spec="activeCheck.spec" />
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
        <Switch v-model="submit" :disabled="blocked" />
      </label>
      <p v-if="submit" class="text-muted-foreground text-xs">{{ t('template.submitHint') }}</p>
    </template>
  </FormPage>
</template>
