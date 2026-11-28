<script setup lang="ts">
import { useQuery, useQueryClient } from '@tanstack/vue-query'
import { CircleAlert, FileText, KeyRound, Link2, LoaderCircle } from 'lucide-vue-next'
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { api, unwrap } from '@/api/client'
import { apiQuery, queriesOf } from '@/api/query'
import ResourceFields from '@/components/ResourceFields.vue'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import FormField from '@/components/common/FormField.vue'
import { Input } from '@/components/ui/input'
import OptionSelect from '@/components/common/OptionSelect.vue'
import State from '@/components/common/State.vue'
import { workspaceFloor } from '@/composables/resourceForm'
import { useAction } from '@/composables/action'
import { toast } from '@/composables/toast'
import { errorText } from '@/i18n/errors'
import { bytes } from '@/lib/format'
import { isSafeLmsUrl } from './deepLink'

const { t, locale } = useI18n()
const route = useRoute()
const queryClient = useQueryClient()
const id = String(route.params.id)

// The picker's link stands for the teacher, once they connected an account
// of IDEKube: in a window of its own, where they sign in.
const session = useQuery({
  ...apiQuery('/v1/canvas/deep-links/{id}', () => ({ params: { path: { id } } })),
  refetchInterval: ({ state: { data } }) => (data && !data.connected ? 3000 : false),
})
const connected = computed(() => !!session.data.value?.connected)
const { data: templates } = useQuery({
  ...apiQuery('/v1/canvas/deep-links/{id}/templates', () => ({ params: { path: { id } } })),
  select: (list) => list.filter((template) => template.published),
  enabled: connected,
})
const connect = () =>
  window.open(`/lti/launches/${id}`, 'idekube-canvas-connect', 'popup,width=640,height=720')
const files = useQuery({
  ...apiQuery('/v1/canvas/deep-links/{id}/files', () => ({ params: { path: { id } } })),
  enabled: () => !!session.data.value?.authorized,
})

const draft = reactive({
  title: '',
  template: '',
  team: '',
  resources: { cpu_m: 2000, memory_mb: 4096 },
})
const teamInitialised = ref(false)
const chosen = ref<string[]>([])
watch(
  () => session.data.value,
  (data) => {
    if (data?.connected && !teamInitialised.value) {
      draft.team = data.team_id ?? ''
      teamInitialised.value = true
    }
  },
  { immediate: true },
)
watch(templates, (list) => {
  if (!draft.template && list?.[0]) draft.template = list[0].id
})
watch(
  () => draft.template,
  (id) => {
    const resources = templates.value?.find((template) => template.id === id)?.published?.spec
      .resources
    if (resources) draft.resources = { cpu_m: resources.cpu_m, memory_mb: resources.memory_mb }
  },
)
watch(
  () => files.data.value,
  (list) => (chosen.value = (list ?? []).map(({ id }) => id)),
)
const size = computed(() =>
  (files.data.value ?? [])
    .filter((f) => chosen.value.includes(f.id))
    .reduce((n, f) => n + f.size, 0),
)

const sessionBaseUrl = computed(
  () => (session.data.value as { base_url?: string } | undefined)?.base_url,
)

// The teacher allows reading their files in a window of the LMS, which tells
// this page once it is done.
const authorize = useAction(
  () => unwrap(api.POST('/v1/canvas/deep-links/{id}/authorize', { params: { path: { id } } })),
  { invalidate: [] },
)
function allow() {
  authorize.mutate(undefined, {
    onSuccess: ({ url }) => {
      if (!isSafeLmsUrl(url, sessionBaseUrl.value)) {
        toast.error(t('modules.canvas.errors.lms_failed'))
        return
      }
      window.open(url, 'idekube-canvas', 'popup,width=640,height=720')
    },
  })
}
function told(event: MessageEvent) {
  if (event.origin === location.origin && event.data?.source === 'idekube-canvas')
    queryClient.invalidateQueries(queriesOf('canvas'))
}
window.addEventListener('message', told)
onBeforeUnmount(() => window.removeEventListener('message', told))

const placing = ref(false)
const place = useAction(
  () =>
    unwrap(
      api.POST('/v1/canvas/deep-links/{id}', {
        params: { path: { id } },
        body: {
          title: draft.title,
          template_id: draft.template,
          team_id: draft.team || null,
          cpu_m: draft.resources.cpu_m ?? 2000,
          memory_mb: draft.resources.memory_mb ?? 4096,
          files: (files.data.value ?? []).filter((f) => chosen.value.includes(f.id)),
        },
      }),
    ),
  { invalidate: [] },
)
// The LMS takes the activity as a form posted back to it, in this frame.
function submit() {
  place.mutate(undefined, {
    onSuccess: (placed) => {
      const { return_url, jwt } = placed
      const baseUrl = (placed as { base_url?: string }).base_url ?? sessionBaseUrl.value
      if (!isSafeLmsUrl(return_url, baseUrl)) {
        toast.error(t('modules.canvas.errors.lti_token'))
        return
      }
      placing.value = true
      const form = document.createElement('form')
      form.method = 'POST'
      form.action = return_url
      const field = document.createElement('input')
      field.type = 'hidden'
      field.name = 'JWT'
      field.value = jwt
      form.append(field)
      document.body.append(form)
      form.submit()
    },
  })
}
</script>

<template>
  <main class="mx-auto max-w-2xl space-y-5 p-5">
    <State
      v-if="session.error.value"
      :icon="CircleAlert"
      tone="danger"
      :title="t('modules.canvas.placeFailed')"
      :body="errorText(session.error.value)"
    />
    <div
      v-else-if="!session.data.value || placing"
      class="text-muted-foreground flex items-center gap-2"
      role="status"
    >
      <LoaderCircle class="size-4 animate-spin" aria-hidden="true" />{{ t('common.loading') }}
    </div>
    <section v-else-if="!connected" class="space-y-4">
      <header>
        <h1 class="text-lg font-semibold">{{ t('modules.canvas.placeTitle') }}</h1>
        <p class="text-muted-foreground">
          {{ t('modules.canvas.pickerConnect', { person: session.data.value.person }) }}
        </p>
      </header>
      <Button @click="connect"><Link2 />{{ t('modules.canvas.connectAccount') }}</Button>
    </section>
    <form v-else class="space-y-5" @submit.prevent="submit">
      <header>
        <h1 class="text-lg font-semibold">{{ t('modules.canvas.placeTitle') }}</h1>
        <p class="text-muted-foreground">
          {{ t('modules.canvas.placeHint', { course: session.data.value.course }) }}
        </p>
      </header>
      <FormField :label="t('modules.canvas.activityTitle')">
        <Input v-model="draft.title" required maxlength="200" />
      </FormField>
      <FormField :label="t('modules.canvas.courseTeam')" :hint="t('modules.canvas.courseTeamHint')">
        <OptionSelect
          v-model="draft.team"
          :options="[
            { value: '', label: t('modules.canvas.noCourseTeam') },
            ...session.data.value.teams.map((tm) => ({ value: tm.id, label: tm.name })),
          ]"
        />
      </FormField>
      <FormField :label="t('workspace.template')">
        <OptionSelect
          v-model="draft.template"
          :options="(templates ?? []).map((tpl) => ({ value: tpl.id, label: tpl.name }))"
        />
      </FormField>
      <ResourceFields
        v-model="draft.resources"
        :keys="['cpu_m', 'memory_mb']"
        :min="workspaceFloor"
      />
      <section class="space-y-2">
        <h2 class="font-semibold">{{ t('modules.canvas.files') }}</h2>
        <p v-if="!session.data.value.files" class="text-muted-foreground">
          {{ t('modules.canvas.filesUnset') }}
        </p>
        <div v-else-if="!session.data.value.authorized" class="flex flex-wrap items-center gap-3">
          <p class="text-muted-foreground flex-1">{{ t('modules.canvas.allowHint') }}</p>
          <Button variant="outline" :loading="authorize.isPending.value" @click="allow">
            <KeyRound />{{ t('modules.canvas.allow') }}
          </Button>
        </div>
        <p v-else-if="files.error.value" class="text-destructive">
          {{ errorText(files.error.value) }}
        </p>
        <template v-else>
          <ul class="border-border max-h-72 overflow-y-auto rounded-md border p-1">
            <li v-for="file in files.data.value" :key="file.id">
              <label class="hover:bg-accent flex h-8 items-center gap-2.5 rounded px-2">
                <Checkbox
                  :model-value="chosen.includes(file.id)"
                  @update:model-value="
                    chosen =
                      $event === true ? [...chosen, file.id] : chosen.filter((c) => c !== file.id)
                  "
                />
                <FileText class="text-muted-foreground size-4" aria-hidden="true" />
                <span class="flex-1 truncate font-mono text-xs">{{ file.path }}</span>
                <span class="text-muted-foreground text-xs">{{ bytes(file.size, locale) }}</span>
              </label>
            </li>
            <li
              v-if="files.data.value && !files.data.value.length"
              class="text-muted-foreground px-2 py-1.5"
            >
              {{ t('modules.canvas.noFiles') }}
            </li>
          </ul>
          <p class="text-muted-foreground text-xs">
            {{ t('modules.canvas.chosenFiles', { n: chosen.length, size: bytes(size, locale) }) }}
          </p>
        </template>
      </section>
      <footer class="flex justify-end">
        <Button type="submit" :loading="place.isPending.value" :disabled="!draft.template">
          {{ t('modules.canvas.place') }}
        </Button>
      </footer>
    </form>
  </main>
</template>
