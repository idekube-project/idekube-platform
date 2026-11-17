<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { TriangleAlert } from 'lucide-vue-next'
import { computed, reactive, ref, watch, watchEffect } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { usageQuery } from '@/api/query'
import ResourceFields, {
  type ResourceKey,
  type ResourceValues,
} from '@/components/ResourceFields.vue'
import Field from '@/components/ui/Field.vue'
import FormDialog from '@/components/ui/FormDialog.vue'
import Input from '@/components/ui/Input.vue'
import Select from '@/components/ui/Select.vue'
import { useAction } from '@/composables/action'
import { useMe } from '@/composables/me'

const open = defineModel<boolean>('open', { required: true })
const props = defineProps<{ workspace?: Schemas['WorkspaceOut'] }>()

const { t } = useI18n()
const { me } = useMe()

const { data: templates } = useQuery({
  queryKey: ['templates', 'enabled'],
  queryFn: () => unwrap(api.GET('/v1/templates', { params: { query: { limit: 200 } } })),
  select: (page) => page.items.filter((template) => template.enabled),
  enabled: () => open.value && !props.workspace,
})
const { data: usage } = useQuery({ ...usageQuery, enabled: open })

const templateId = ref('')
const name = ref('')
const idleMinutes = ref<number | null>(null)
const resources = reactive<ResourceValues>({})

watch(open, (value) => {
  if (!value) return
  const { workspace } = props
  templateId.value = ''
  name.value = workspace?.name ?? ''
  idleMinutes.value = workspace ? workspace.idle_timeout_s / 60 : null
  Object.assign(resources, {
    cpu_m: workspace?.cpu_m,
    memory_mb: workspace?.memory_mb,
    gpu: workspace?.gpu,
    storage_mb: undefined,
  })
})
watchEffect(() => {
  if (open.value && !props.workspace) templateId.value ||= templates.value?.[0]?.id ?? ''
})
// Quota is only known for the signed-in user; a manager editing someone else's workspace is unbounded here.
const max = computed<ResourceValues | undefined>(() => {
  const { workspace } = props
  if (!usage.value || (workspace && workspace.owner_id !== me.value?.id)) return undefined
  const { quota, used } = usage.value
  const held = (key: 'cpu_m' | 'memory_mb' | 'gpu') =>
    workspace?.desired === 'running' ? workspace[key] : 0
  return {
    cpu_m: quota.cpu_m - used.cpu_m + held('cpu_m'),
    memory_mb: quota.memory_mb - used.memory_mb + held('memory_mb'),
    gpu: quota.gpu - used.gpu + held('gpu'),
    storage_mb: quota.storage_mb - used.storage_mb,
  }
})
watch(templateId, (id) => {
  const template = templates.value?.find((item) => item.id === id)
  if (!template) return
  for (const [key, value] of Object.entries(template.resolved.resources ?? {}) as [
    ResourceKey,
    number,
  ][])
    resources[key] = Math.min(value, max.value?.[key] ?? value)
})

const keys = computed(() => {
  const gpu = (max.value?.gpu ?? 1) > 0 || (resources.gpu ?? 0) > 0
  const shown: ResourceKey[] = ['cpu_m', 'memory_mb']
  if (gpu) shown.push('gpu')
  if (!props.workspace) shown.push('storage_mb')
  return shown
})

const save = useAction(
  () => {
    const body = {
      name: name.value,
      cpu_m: resources.cpu_m,
      memory_mb: resources.memory_mb,
      gpu: resources.gpu ?? 0,
      idle_timeout_s: idleMinutes.value === null ? null : Math.round(idleMinutes.value * 60),
    }
    return props.workspace
      ? unwrap(
          api.PATCH('/v1/workspaces/{workspace_id}', {
            params: { path: { workspace_id: props.workspace.id } },
            body,
          }),
        )
      : unwrap(
          api.POST('/v1/workspaces', {
            body: {
              ...body,
              template_id: templateId.value,
              storage_mb: resources.storage_mb,
              description: '',
              start: true,
            },
          }),
        )
  },
  {
    invalidate: ['workspaces', 'usage', 'volumes'],
    success: () =>
      t(props.workspace ? 'workspace.saved' : 'workspace.created', { name: name.value }),
    done: () => (open.value = false),
  },
)
</script>

<template>
  <FormDialog
    v-model:open="open"
    :title="workspace ? t('workspace.editTitle', { name: workspace.name }) : t('workspace.create')"
    :action="workspace ? t('common.save') : t('workspace.create')"
    :loading="save.isPending.value"
    @submit="save.mutate()"
  >
    <p
      v-if="workspace?.desired === 'running'"
      class="bg-warn-soft text-warn-text flex items-start gap-2.5 rounded-lg p-3"
    >
      <TriangleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
      {{ t('workspace.restartNote') }}
    </p>
    <Field v-if="!workspace" :label="t('workspace.template')">
      <Select
        v-model="templateId"
        :options="(templates ?? []).map(({ id, name }) => ({ value: id, label: name }))"
        :placeholder="
          t(templates?.length === 0 ? 'workspace.noTemplates' : 'workspace.pickTemplate')
        "
        required
      />
    </Field>
    <Field :label="t('common.name')">
      <Input v-model="name" required maxlength="64" autocomplete="off" />
    </Field>
    <ResourceFields v-model="resources" :keys :max :min="{ storage_mb: 128 }" />
    <Field
      :label="t('workspace.idleTimeout')"
      :hint="t(workspace ? 'workspace.idleHint' : 'workspace.idleHintCreate')"
    >
      <Input v-model="idleMinutes" type="number" min="0" step="1" :suffix="t('common.minutes')" />
    </Field>
  </FormDialog>
</template>
