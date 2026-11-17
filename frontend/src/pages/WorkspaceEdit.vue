<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { TriangleAlert } from 'lucide-vue-next'
import { RadioGroupItem, RadioGroupRoot } from 'reka-ui'
import { computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { api, unwrap } from '@/api/client'
import { metaQuery } from '@/api/query'
import FormPage from '@/components/FormPage.vue'
import FormSection from '@/components/FormSection.vue'
import ResourceFields, { type ResourceKey } from '@/components/ResourceFields.vue'
import Field from '@/components/ui/Field.vue'
import Input from '@/components/ui/Input.vue'
import Switch from '@/components/ui/Switch.vue'
import UsageMeters from '@/components/UsageMeters.vue'
import { useAction } from '@/composables/action'
import { useDraft } from '@/composables/draft'
import { useMe } from '@/composables/me'
import { cores, size } from '@/lib/format'

const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const { me, can } = useMe()
const id = route.params.id as string | undefined

const { data: meta } = useQuery(metaQuery)
const { data: workspace, error } = useQuery({
  queryKey: ['workspaces', 'detail', id],
  queryFn: () =>
    unwrap(api.GET('/v1/workspaces/{workspace_id}', { params: { path: { workspace_id: id! } } })),
  enabled: !!id,
})
const { data: templates } = useQuery({
  queryKey: ['templates', 'enabled'],
  queryFn: () => unwrap(api.GET('/v1/templates', { params: { query: { limit: 200 } } })),
  select: (page) => page.items.filter((template) => template.enabled),
  enabled: !id,
})

const ownerId = computed(() => (id ? workspace.value?.owner_id : me.value?.id))
const foreign = computed(() => ownerId.value !== me.value?.id)
const usageWanted = computed(() => !!ownerId.value && (!foreign.value || can('user:read')))
const { data: usage, isFetched: usageSettled } = useQuery({
  queryKey: ['usage', ownerId],
  queryFn: () =>
    foreign.value
      ? unwrap(
          api.GET('/v1/users/{user_id}/usage', { params: { path: { user_id: ownerId.value! } } }),
        )
      : unwrap(api.GET('/v1/users/me/usage')),
  enabled: usageWanted,
})

const held = computed(() => {
  const running = workspace.value?.desired === 'running' ? workspace.value : undefined
  return { cpu_m: running?.cpu_m ?? 0, memory_mb: running?.memory_mb ?? 0, gpu: running?.gpu ?? 0 }
})
const free = computed(() => {
  if (!usage.value) return undefined
  const { quota, used } = usage.value
  return {
    cpu_m: quota.cpu_m - used.cpu_m + held.value.cpu_m,
    memory_mb: quota.memory_mb - used.memory_mb + held.value.memory_mb,
    gpu: quota.gpu - used.gpu + held.value.gpu,
    storage_mb: quota.storage_mb - used.storage_mb,
  }
})

type Template = NonNullable<typeof templates.value>[number]
type Amount = number | null
interface Draft {
  template_id: string
  name: string
  description: string
  cpu_m: Amount
  memory_mb: Amount
  gpu: Amount
  storage_mb: Amount
  idle_minutes: Amount
  start: boolean
}

const FALLBACK = { cpu_m: 2000, memory_mb: 4096, gpu: 0, storage_mb: 10240 }
function defaults(template?: Template) {
  const wanted = { ...FALLBACK, ...template?.resolved.resources }
  const fit = (key: keyof typeof FALLBACK) =>
    Math.min(wanted[key], free.value?.[key] ?? wanted[key])
  return {
    cpu_m: fit('cpu_m'),
    memory_mb: fit('memory_mb'),
    gpu: fit('gpu'),
    storage_mb: fit('storage_mb'),
  }
}

const { draft, dirty, settle } = useDraft<Draft>(() => {
  if (usageWanted.value && !usageSettled.value) return undefined
  if (!id)
    return (
      templates.value && {
        template_id: templates.value[0]?.id ?? '',
        name: '',
        description: '',
        ...defaults(templates.value[0]),
        idle_minutes: null,
        start: true,
      }
    )
  const ws = workspace.value
  return (
    ws && {
      template_id: '',
      name: ws.name,
      description: ws.description,
      cpu_m: ws.cpu_m,
      memory_mb: ws.memory_mb,
      gpu: ws.gpu,
      storage_mb: 0,
      idle_minutes: ws.idle_timeout_s / 60,
      start: true,
    }
  )
})

const template = computed(() => templates.value?.find(({ id }) => id === draft.value?.template_id))
watch(
  () => draft.value?.template_id,
  (next, previous) => previous && next && Object.assign(draft.value!, defaults(template.value)),
)

const resourceKeys = computed<ResourceKey[]>(() =>
  (free.value?.gpu ?? 1) > 0 || draft.value?.gpu
    ? ['cpu_m', 'memory_mb', 'gpu']
    : ['cpu_m', 'memory_mb'],
)

const projected = computed(() => {
  if (!usage.value || !draft.value) return undefined
  const { quota, used } = usage.value
  const form = draft.value
  const counts = id ? workspace.value?.desired === 'running' : form.start
  const running = (key: 'cpu_m' | 'memory_mb' | 'gpu') =>
    used[key] - held.value[key] + (counts ? (form[key] ?? 0) : 0)
  return {
    quota,
    used: {
      workspaces: used.workspaces + (id ? 0 : 1),
      cpu_m: running('cpu_m'),
      memory_mb: running('memory_mb'),
      gpu: running('gpu'),
      storage_mb: used.storage_mb + (id ? 0 : (form.storage_mb ?? 0)),
    },
  }
})

const back = computed(() => ({ name: 'workspaces', query: id ? { ws: id } : {} }))
const save = useAction(
  () => {
    const {
      template_id,
      start,
      storage_mb,
      idle_minutes,
      name,
      description,
      cpu_m,
      memory_mb,
      gpu,
    } = draft.value!
    const body = {
      name,
      description,
      cpu_m,
      memory_mb,
      gpu: gpu ?? 0,
      idle_timeout_s: idle_minutes === null ? null : Math.round(idle_minutes * 60),
    }
    return id
      ? unwrap(
          api.PATCH('/v1/workspaces/{workspace_id}', {
            params: { path: { workspace_id: id } },
            body: { ...body, idle_timeout_s: body.idle_timeout_s ?? meta.value?.idle_timeout_s },
          }),
        )
      : unwrap(api.POST('/v1/workspaces', { body: { ...body, template_id, start, storage_mb } }))
  },
  {
    invalidate: ['workspaces', 'usage', 'volumes'],
    success: () => t(id ? 'workspace.saved' : 'workspace.created', { name: draft.value!.name }),
    done: () => {
      settle()
      router.push(back.value)
    },
  },
)

const templateSummary = ({ resolved: { resources } }: Template) =>
  [
    `${cores(resources?.cpu_m ?? 0, locale.value)} vCPU`,
    size(resources?.memory_mb ?? 0, locale.value),
    resources?.gpu ? `${resources.gpu} GPU` : '',
    t('template.disk', { size: size(resources?.storage_mb ?? 0, locale.value) }),
  ]
    .filter(Boolean)
    .join(' · ')
</script>

<template>
  <FormPage
    :title="id ? t('workspace.editTitle', { name: workspace?.name ?? '' }) : t('workspace.create')"
    :back
    :back-label="t('nav.workspaces')"
    :action="id ? t('common.save') : t('workspace.create')"
    :ready="!!draft"
    :dirty
    :loading="save.isPending.value"
    :error
    @submit="save.mutate()"
  >
    <template v-if="draft">
      <p
        v-if="workspace?.desired === 'running'"
        class="bg-warn-soft text-warn-text flex items-start gap-2.5 rounded-lg p-3"
      >
        <TriangleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
        {{ t('workspace.restartNote') }}
      </p>

      <FormSection v-if="!id" :title="t('workspace.template')">
        <p v-if="!templates?.length" class="text-muted">{{ t('workspace.noTemplates') }}</p>
        <RadioGroupRoot
          v-model="draft.template_id"
          required
          :aria-label="t('workspace.template')"
          class="grid gap-3 sm:grid-cols-2"
        >
          <RadioGroupItem
            v-for="item in templates"
            :key="item.id"
            :value="item.id"
            class="border-line-strong hover:border-muted data-[state=checked]:border-brand data-[state=checked]:bg-brand-soft/50 data-[state=checked]:ring-brand flex min-w-0 flex-col rounded-lg border p-3.5 text-left transition-colors data-[state=checked]:ring-1"
          >
            <span class="block font-medium">{{ item.name }}</span>
            <span v-if="item.description" class="text-muted mt-0.5 block">{{
              item.description
            }}</span>
            <span
              class="text-muted mt-2 block truncate font-mono text-xs"
              :title="item.resolved.image"
            >
              {{ item.resolved.image }}
            </span>
            <span class="text-muted mt-1 block text-xs tabular-nums">{{
              templateSummary(item)
            }}</span>
          </RadioGroupItem>
        </RadioGroupRoot>
      </FormSection>

      <FormSection :title="t('form.basics')">
        <Field :label="t('common.name')">
          <Input v-model="draft.name" required maxlength="64" autocomplete="off" />
        </Field>
        <Field :label="t('common.description')" :hint="t('form.optional')">
          <Input v-model="draft.description" autocomplete="off" />
        </Field>
      </FormSection>

      <FormSection :title="t('workspace.resources')">
        <ResourceFields v-model="draft" :keys="resourceKeys" :max="free" />
      </FormSection>

      <FormSection v-if="!id" :title="t('resources.storage_mb')" :hint="t('workspace.storageHint')">
        <ResourceFields
          v-model="draft"
          :keys="['storage_mb']"
          :max="free"
          :min="{ storage_mb: 128 }"
          :labels="{ storage_mb: t('workspace.homeSize') }"
        />
      </FormSection>

      <FormSection :title="t('workspace.lifecycle')">
        <Field :label="t('workspace.idleTimeout')" :hint="t('workspace.idleHintCreate')">
          <Input
            v-model="draft.idle_minutes"
            type="number"
            min="0"
            step="1"
            :placeholder="String((meta?.idle_timeout_s ?? 0) / 60)"
            :suffix="t('common.minutes')"
          />
        </Field>
        <label v-if="!id" class="flex items-center justify-between gap-4">
          <span class="text-[13px] font-medium">{{ t('workspace.startNow') }}</span>
          <Switch v-model="draft.start" />
        </label>
      </FormSection>
    </template>

    <template #aside>
      <dl v-if="template" class="space-y-1">
        <dt class="text-muted text-xs">{{ t('workspace.template') }}</dt>
        <dd class="font-medium">{{ template.name }}</dd>
      </dl>
      <div v-if="projected">
        <h3 class="text-muted mb-3 text-xs">
          {{ t(id ? 'usage.afterSave' : 'usage.afterCreate') }}
        </h3>
        <UsageMeters :usage="projected" />
      </div>
    </template>
  </FormPage>
</template>
