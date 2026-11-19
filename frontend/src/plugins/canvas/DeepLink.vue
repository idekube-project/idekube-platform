<script setup lang="ts">
import { useQuery, useQueryClient } from '@tanstack/vue-query'
import { CircleAlert, FileText, KeyRound, LoaderCircle } from 'lucide-vue-next'
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { api, unwrap } from '@/api/client'
import ResourceFields from '@/components/ResourceFields.vue'
import Button from '@/components/ui/Button.vue'
import Checkbox from '@/components/ui/Checkbox.vue'
import Field from '@/components/ui/Field.vue'
import Input from '@/components/ui/Input.vue'
import Select from '@/components/ui/Select.vue'
import State from '@/components/ui/State.vue'
import { useAction } from '@/composables/action'
import { errorText } from '@/i18n/errors'
import { bytes } from '@/lib/format'
import { useLtiSignIn } from './lti'

const { t, locale } = useI18n()
const route = useRoute()
const queryClient = useQueryClient()
const id = String(route.params.id)
const { ready, error: signInError } = useLtiSignIn()

const session = useQuery({
  queryKey: ['canvas', 'deep-link', id],
  queryFn: () => unwrap(api.GET('/v1/canvas/deep-links/{id}', { params: { path: { id } } })),
  enabled: ready,
})
const { data: templates } = useQuery({
  queryKey: ['templates', 'usable'],
  queryFn: () =>
    unwrap(api.GET('/v1/templates', { params: { query: { scope: 'usable', limit: 100 } } })),
  select: (page) => page.items.filter((template) => template.published),
  enabled: ready,
})
const files = useQuery({
  queryKey: ['canvas', 'deep-link', id, 'files'],
  queryFn: () => unwrap(api.GET('/v1/canvas/deep-links/{id}/files', { params: { path: { id } } })),
  enabled: () => !!session.data.value?.authorized,
})

const draft = reactive({ title: '', template: '', resources: { cpu_m: 2000, memory_mb: 4096 } })
const chosen = ref<string[]>([])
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

// The teacher allows reading their files in a window of the LMS, which tells
// this page once it is done.
const authorize = useAction(
  () => unwrap(api.POST('/v1/canvas/deep-links/{id}/authorize', { params: { path: { id } } })),
  { invalidate: [] },
)
function allow() {
  authorize.mutate(undefined, {
    onSuccess: ({ url }) => window.open(url, 'idekube-canvas', 'popup,width=640,height=720'),
  })
}
function told(event: MessageEvent) {
  if (event.origin === location.origin && event.data?.source === 'idekube-canvas')
    queryClient.invalidateQueries({ queryKey: ['canvas', 'deep-link', id] })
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
    onSuccess: ({ return_url, jwt }) => {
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
      v-if="signInError || session.error.value"
      :icon="CircleAlert"
      tone="danger"
      :title="t('plugins.canvas.placeFailed')"
      :body="errorText(signInError ?? session.error.value)"
    />
    <div
      v-else-if="!session.data.value || placing"
      class="text-muted flex items-center gap-2"
      role="status"
    >
      <LoaderCircle class="size-4 animate-spin" aria-hidden="true" />{{ t('common.loading') }}
    </div>
    <form v-else class="space-y-5" @submit.prevent="submit">
      <header>
        <h1 class="text-lg font-semibold">{{ t('plugins.canvas.placeTitle') }}</h1>
        <p class="text-muted">
          {{ t('plugins.canvas.placeHint', { course: session.data.value.course }) }}
        </p>
      </header>
      <Field :label="t('plugins.canvas.activityTitle')">
        <Input v-model="draft.title" required maxlength="200" />
      </Field>
      <Field :label="t('workspace.template')">
        <Select
          v-model="draft.template"
          :options="(templates ?? []).map((tpl) => ({ value: tpl.id, label: tpl.name }))"
        />
      </Field>
      <ResourceFields v-model="draft.resources" :keys="['cpu_m', 'memory_mb']" />
      <section class="space-y-2">
        <h2 class="font-semibold">{{ t('plugins.canvas.files') }}</h2>
        <p v-if="!session.data.value.files" class="text-muted">
          {{ t('plugins.canvas.filesUnset') }}
        </p>
        <div v-else-if="!session.data.value.authorized" class="flex flex-wrap items-center gap-3">
          <p class="text-muted flex-1">{{ t('plugins.canvas.allowHint') }}</p>
          <Button :loading="authorize.isPending.value" @click="allow">
            <KeyRound />{{ t('plugins.canvas.allow') }}
          </Button>
        </div>
        <p v-else-if="files.error.value" class="text-danger-text">
          {{ errorText(files.error.value) }}
        </p>
        <template v-else>
          <ul class="border-line max-h-72 overflow-y-auto rounded-md border p-1">
            <li v-for="file in files.data.value" :key="file.id">
              <label class="hover:bg-raised flex h-8 items-center gap-2.5 rounded px-2">
                <Checkbox
                  :model-value="chosen.includes(file.id)"
                  @update:model-value="
                    chosen =
                      $event === true ? [...chosen, file.id] : chosen.filter((c) => c !== file.id)
                  "
                />
                <FileText class="text-muted size-4" aria-hidden="true" />
                <span class="flex-1 truncate font-mono text-xs">{{ file.path }}</span>
                <span class="text-muted text-xs">{{ bytes(file.size, locale) }}</span>
              </label>
            </li>
            <li v-if="files.data.value && !files.data.value.length" class="text-muted px-2 py-1.5">
              {{ t('plugins.canvas.noFiles') }}
            </li>
          </ul>
          <p class="text-muted text-xs">
            {{ t('plugins.canvas.chosenFiles', { n: chosen.length, size: bytes(size, locale) }) }}
          </p>
        </template>
      </section>
      <footer class="flex justify-end">
        <Button
          type="submit"
          variant="primary"
          :loading="place.isPending.value"
          :disabled="!draft.template"
        >
          {{ t('plugins.canvas.place') }}
        </Button>
      </footer>
    </form>
  </main>
</template>
