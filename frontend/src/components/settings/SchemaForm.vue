<script setup lang="ts">
import { ChevronRight } from 'lucide-vue-next'
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Button } from '@/components/ui/button'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'
import { FieldGroup } from '@/components/ui/field'
import { fields, shown, type JsonSchema } from '@/lib/schemaForm'
import SchemaField from './SchemaField.vue'
import type { FieldText } from './text'

const model = defineModel<Record<string, unknown>>({ required: true })
const props = defineProps<{
  schema: JsonSchema
  // Where $defs are; the schema itself, unless it is nested.
  root?: JsonSchema
  def?: string
  text: FieldText
  // Settings: the fields set by hand, which a reset hands back.
  overridden?: string[]
  // Overrides of other values (a worker's): an absent field inherits
  // what inherited holds.
  inherited?: Record<string, unknown>
  disabled?: boolean
}>()
defineEmits<{ reset: [key: string] }>()

const { t } = useI18n()
const all = computed(() =>
  fields(props.schema, props.root ?? props.schema).filter((field) => shown(field, model.value)),
)
const basic = computed(() => all.value.filter((field) => !field.advanced))
const advanced = computed(() => all.value.filter((field) => field.advanced))
// Folded unless one of them was set by hand.
const unfolded = ref(
  advanced.value.some((field) =>
    props.inherited ? field.key in model.value : props.overridden?.includes(field.key),
  ),
)

const customised = (key: string) =>
  props.inherited ? key in model.value : !!props.overridden?.includes(key)

// A new object each time, so that a nested form reaches the page's draft
// through its parents. An override emptied inherits again.
function set(key: string, value: unknown) {
  const next = { ...model.value }
  if (props.inherited && (value === null || value === '')) delete next[key]
  else next[key] = value
  model.value = next
}
</script>

<template>
  <FieldGroup class="gap-6">
    <SchemaField
      v-for="field in basic"
      :key="field.key"
      :field
      :root="root ?? schema"
      :def
      :text
      :model-value="model[field.key]"
      :inherited="inherited?.[field.key]"
      :inheriting="!!inherited && !(field.key in model)"
      :customised="customised(field.key)"
      :disabled
      @update:model-value="(value) => set(field.key, value)"
      @reset="$emit('reset', field.key)"
    />
    <Collapsible v-if="advanced.length" v-model:open="unfolded">
      <CollapsibleTrigger as-child>
        <Button variant="ghost" size="sm" class="text-muted-foreground -ml-2.5">
          <ChevronRight class="transition-transform" :class="unfolded && 'rotate-90'" />
          {{ t('form.advanced', advanced.length) }}
        </Button>
      </CollapsibleTrigger>
      <CollapsibleContent>
        <FieldGroup class="border-border mt-3 ml-1.5 gap-6 border-l pl-5">
          <SchemaField
            v-for="field in advanced"
            :key="field.key"
            :field
            :root="root ?? schema"
            :def
            :text
            :model-value="model[field.key]"
            :inherited="inherited?.[field.key]"
            :inheriting="!!inherited && !(field.key in model)"
            :customised="customised(field.key)"
            :disabled
            @update:model-value="(value) => set(field.key, value)"
            @reset="$emit('reset', field.key)"
          />
        </FieldGroup>
      </CollapsibleContent>
    </Collapsible>
  </FieldGroup>
</template>
