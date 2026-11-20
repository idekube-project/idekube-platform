<script setup lang="ts">
import { RotateCcw } from 'lucide-vue-next'
import { computed } from 'vue'
import EntriesEditor from '@/components/common/EntriesEditor.vue'
import FormField from '@/components/common/FormField.vue'
import IconButton from '@/components/common/IconButton.vue'
import { Input } from '@/components/ui/input'
import JsonEditor from '@/components/common/JsonEditor.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import { Switch } from '@/components/ui/switch'
import { fields, type Field as SchemaField, type JsonSchema } from '@/lib/schemaForm'

const draft = defineModel<Record<string, unknown>>({ required: true })
const props = defineProps<{
  schema: JsonSchema
  label: (field: SchemaField) => string
  placeholders?: Record<string, unknown>
  sparse?: boolean
  disabled?: boolean
  resetLabel?: string
}>()
defineEmits<{ reset: [key: string] }>()

const visible = computed(() => fields(props.schema))

function set(key: string, value: unknown) {
  if (props.sparse && (value === '' || value === null)) delete draft.value[key]
  else draft.value[key] = value
}
const scalar = (key: string) => draft.value[key] as string | number | undefined
const placeholder = (key: string) => String(props.placeholders?.[key] ?? '')
</script>

<template>
  <fieldset :disabled class="space-y-4">
    <div v-for="field in visible" :key="field.key" class="flex items-start gap-1">
      <div class="min-w-0 flex-1">
        <label v-if="field.kind === 'boolean'" class="flex items-center justify-between gap-4">
          <span class="text-[13px] font-medium">{{ label(field) }}</span>
          <Switch
            :model-value="Boolean(draft[field.key])"
            :disabled
            @update:model-value="(value) => set(field.key, value)"
          />
        </label>
        <EntriesEditor
          v-else-if="field.kind === 'list' || field.kind === 'map'"
          :model-value="
            (draft[field.key] as string[] | undefined) ?? (field.kind === 'list' ? [] : {})
          "
          :label="label(field)"
          :pairs="field.kind === 'map'"
          :disabled
          @update:model-value="(value) => set(field.key, value)"
        />
        <FormField v-else :label="label(field)" :hint="field.description">
          <OptionSelect
            v-if="field.kind === 'enum'"
            :model-value="String(draft[field.key] ?? '')"
            :options="field.options.map((value) => ({ value, label: value }))"
            :disabled
            @update:model-value="(value) => set(field.key, value)"
          />
          <JsonEditor
            v-else-if="field.kind === 'json'"
            :model-value="draft[field.key]"
            @update:model-value="(value) => set(field.key, value)"
          />
          <Input
            v-else
            :model-value="scalar(field.key)"
            :type="
              field.kind === 'string' ? 'text' : field.kind === 'secret' ? 'password' : 'number'
            "
            :step="field.kind === 'number' ? 'any' : undefined"
            :required="
              field.required || (!sparse && field.kind !== 'string' && field.kind !== 'secret')
            "
            :placeholder="placeholder(field.key)"
            autocomplete="off"
            @update:model-value="(value) => set(field.key, value)"
          />
        </FormField>
      </div>
      <IconButton
        v-if="resetLabel && !disabled"
        :label="resetLabel"
        @click="$emit('reset', field.key)"
      >
        <RotateCcw />
      </IconButton>
    </div>
  </fieldset>
</template>
