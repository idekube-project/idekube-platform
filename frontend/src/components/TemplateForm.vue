<script setup lang="ts">
import { TabsContent, TabsList, TabsRoot, TabsTrigger } from 'reka-ui'
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import ResourceFields, { type ResourceValues } from '@/components/ResourceFields.vue'
import SchemaForm from '@/components/SchemaForm.vue'
import Field from '@/components/ui/Field.vue'
import FormDialog from '@/components/ui/FormDialog.vue'
import Input from '@/components/ui/Input.vue'
import JsonEditor from '@/components/ui/JsonEditor.vue'
import { useAction } from '@/composables/action'
import { clone } from '@/lib/schemaForm'
import { TEMPLATE_SCHEMA } from '@/lib/templateSchema'

const open = defineModel<boolean>('open', { required: true })
const props = defineProps<{ template?: Schemas['TemplateOut'] }>()

const { t } = useI18n()
const tab = ref('form')
const form = reactive({ name: '', description: '' })
const spec = ref<Record<string, unknown>>({})

const DEFAULT_RESOURCES = { cpu_m: 2000, memory_mb: 4096, storage_mb: 10240, gpu: 0 }

watch(open, (value) => {
  if (!value) return
  tab.value = 'form'
  form.name = props.template?.name ?? ''
  form.description = props.template?.description ?? ''
  spec.value = clone({
    ...props.template?.spec,
    resources: props.template?.resolved.resources ?? DEFAULT_RESOURCES,
  })
})

const resources = computed({
  get: () => spec.value.resources as ResourceValues,
  set: (value) => (spec.value.resources = value),
})

const save = useAction(
  () => {
    const body = { ...form, spec: spec.value }
    return props.template
      ? unwrap(
          api.PATCH('/v1/templates/{template_id}', {
            params: { path: { template_id: props.template.id } },
            body,
          }),
        )
      : unwrap(api.POST('/v1/templates', { body: { ...body, enabled: true } }))
  },
  {
    invalidate: ['templates'],
    success: () => t(props.template ? 'template.saved' : 'template.created', { name: form.name }),
    done: () => (open.value = false),
  },
)
</script>

<template>
  <FormDialog
    v-model:open="open"
    :title="template ? t('template.editTitle', { name: template.name }) : t('template.create')"
    :action="template ? t('common.save') : t('template.create')"
    :loading="save.isPending.value"
    @submit="save.mutate()"
  >
    <Field :label="t('common.name')">
      <Input v-model="form.name" required maxlength="64" autocomplete="off" />
    </Field>
    <Field :label="t('common.description')">
      <Input v-model="form.description" autocomplete="off" />
    </Field>

    <TabsRoot v-model="tab">
      <TabsList class="border-line mb-4 flex gap-4 border-b" :aria-label="t('template.spec')">
        <TabsTrigger
          v-for="value in ['form', 'json']"
          :key="value"
          :value
          class="text-muted data-[state=active]:border-brand data-[state=active]:text-fg -mb-px border-b-2 border-transparent pb-2 font-medium"
        >
          {{ t(`template.tab.${value}`) }}
        </TabsTrigger>
      </TabsList>
      <TabsContent value="form" class="space-y-4">
        <SchemaForm
          v-model="spec"
          :schema="TEMPLATE_SCHEMA"
          :label="(field) => t(`template.field.${field.key}`)"
          :placeholders="template?.resolved"
          sparse
        />
        <fieldset>
          <legend class="text-muted mb-3 text-xs font-medium">{{ t('template.defaults') }}</legend>
          <ResourceFields v-model="resources" :keys="['cpu_m', 'memory_mb', 'storage_mb', 'gpu']" />
        </fieldset>
      </TabsContent>
      <TabsContent value="json">
        <p class="text-muted mb-2 text-xs">{{ t('template.jsonHint') }}</p>
        <JsonEditor v-model="spec" :rows="16" />
      </TabsContent>
    </TabsRoot>
  </FormDialog>
</template>
