<script setup lang="ts">
import { RotateCcw } from 'lucide-vue-next'
import { computed, defineAsyncComponent, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import CheckedInput from '@/components/common/CheckedInput.vue'
import EntriesEditor from '@/components/common/EntriesEditor.vue'
import MultiTagSelect from '@/components/common/MultiTagSelect.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import { Button } from '@/components/ui/button'
import {
  Field,
  FieldContent,
  FieldDescription,
  FieldLabel,
  FieldLegend,
  FieldSet,
} from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { useAccelerators } from '@/composables/accelerators'
import { clone, type Field as SchemaFieldType, type JsonSchema } from '@/lib/schemaForm'
import ObjectList from './ObjectList.vue'
import SchemaForm from './SchemaForm.vue'
import type { FieldText } from './text'
import UnitInput from './UnitInput.vue'

const YamlEditor = defineAsyncComponent(() => import('@/components/common/YamlEditor.vue'))

const props = defineProps<{
  field: SchemaFieldType
  root: JsonSchema
  def?: string
  text: FieldText
  modelValue: unknown
  // Overrides of other values: what the field inherits, and whether it does.
  inherited?: unknown
  inheriting?: boolean
  customised: boolean
  disabled?: boolean
}>()
const emit = defineEmits<{ 'update:modelValue': [value: unknown]; reset: [] }>()

const { t } = useI18n()
const id = useId()
const words = computed(() => props.text(props.field.key, props.def))
const sparse = computed(() => props.inheriting !== undefined && props.inherited !== undefined)
// What the controls of a structured field show: its value, or what it inherits.
const value = computed(() => (props.inheriting ? props.inherited : props.modelValue))
const update = (value: unknown) => emit('update:modelValue', value)
// The value as each control takes it.
const number = computed(() => props.modelValue as number | null | undefined)
const string = computed(() => props.modelValue as string | undefined)
const inheritedNumber = computed(() => props.inherited as number | undefined)
const nested = computed(() => (value.value ?? {}) as Record<string, unknown>)
const entries = computed(
  () =>
    (value.value ?? (props.field.kind === 'list' ? [] : {})) as string[] | Record<string, string>,
)
const selectedList = computed(() => (Array.isArray(value.value) ? (value.value as string[]) : []))
const multiselectOptions = computed(() =>
  props.field.options.map((option) => ({ value: option, label: optionLabel(option) })),
)
const objects = computed(() => (value.value ?? []) as Record<string, unknown>[])
const scalarText = (value: unknown) => (value == null ? '' : String(value))
// A switch cannot say "inherit": overrides choose among three.
const tristate = computed(() => [
  {
    value: '',
    label: t('form.inherit', {
      value: props.inherited ? t('form.on') : t('form.off'),
    }),
  },
  { value: 'true', label: t('form.on') },
  { value: 'false', label: t('form.off') },
])
const optionLabel = (value: string) => words.value.option?.(value) ?? value
const enumOptions = computed(() => [
  ...(sparse.value
    ? [{ value: '', label: t('form.inherit', { value: optionLabel(String(props.inherited)) }) }]
    : []),
  ...props.field.options.map((option) => ({ value: option, label: optionLabel(option) })),
])
const isAcceleratorMap = computed(
  () => (props.def === 'Prices' || props.def === 'Quota') && props.field.key === 'accelerators',
)
const { classes: acceleratorClasses } = useAccelerators(isAcceleratorMap)
const keyOptions = computed(() =>
  isAcceleratorMap.value
    ? acceleratorClasses.value.map((c) => ({
        value: c.name,
        label: c.title ? `${c.title} (${c.name})` : c.name,
      }))
    : undefined,
)
</script>

<template>
  <Field v-if="field.kind === 'boolean' && !sparse" orientation="horizontal" class="items-start">
    <FieldContent>
      <FieldLabel :for="id">{{ words.label }}</FieldLabel>
      <FieldDescription v-if="words.hint">{{ words.hint }}</FieldDescription>
    </FieldContent>
    <Button
      v-if="customised && !disabled"
      variant="ghost"
      size="xs"
      class="text-muted-foreground"
      @click="$emit('reset')"
    >
      <RotateCcw />{{ t('settings.reset') }}
    </Button>
    <Switch :id :model-value="Boolean(modelValue)" :disabled @update:model-value="update" />
  </Field>

  <FieldSet v-else-if="field.kind === 'object'" class="gap-4">
    <div class="flex items-center gap-2">
      <FieldLegend variant="label" class="mb-0">{{ words.label }}</FieldLegend>
      <span class="flex-1" />
      <Button
        v-if="inheriting && !disabled"
        variant="outline"
        size="xs"
        @click="update(clone(inherited))"
      >
        {{ t('form.customise') }}
      </Button>
      <Button
        v-else-if="customised && !disabled"
        variant="ghost"
        size="xs"
        class="text-muted-foreground"
        @click="$emit('reset')"
      >
        <RotateCcw />{{ sparse ? t('form.inheritAgain') : t('settings.reset') }}
      </Button>
    </div>
    <FieldDescription v-if="words.hint" class="-mt-2">{{ words.hint }}</FieldDescription>
    <SchemaForm
      :model-value="nested"
      :schema="field.schema!"
      :root
      :def="field.def"
      :text
      :disabled="disabled || inheriting"
      class="border-border border-l pl-4"
      @update:model-value="update"
    />
  </FieldSet>

  <Field v-else>
    <div class="flex min-h-6 items-center gap-2">
      <FieldLabel :for="id">{{ words.label }}</FieldLabel>
      <span class="flex-1" />
      <Button
        v-if="
          inheriting &&
          !disabled &&
          ['multiselect', 'list', 'map', 'objects', 'code'].includes(field.kind)
        "
        variant="outline"
        size="xs"
        @click="update(clone(inherited))"
      >
        {{ t('form.customise') }}
      </Button>
      <Button
        v-else-if="customised && !disabled"
        variant="ghost"
        size="xs"
        class="text-muted-foreground"
        @click="$emit('reset')"
      >
        <RotateCcw />{{ sparse ? t('form.inheritAgain') : t('settings.reset') }}
      </Button>
    </div>

    <OptionSelect
      v-if="field.kind === 'boolean'"
      :id
      :model-value="scalarText(modelValue)"
      :options="tristate"
      :disabled
      @update:model-value="(v) => update(v === '' ? null : v === 'true')"
    />
    <OptionSelect
      v-else-if="field.kind === 'enum'"
      :id
      :model-value="scalarText(modelValue)"
      :options="enumOptions"
      :disabled
      @update:model-value="(v) => update(sparse && v === '' ? null : v)"
    />
    <UnitInput
      v-else-if="(field.kind === 'integer' || field.kind === 'number') && field.unit"
      :id
      :model-value="number"
      :unit="field.unit"
      :of="words.label"
      :placeholder="inheritedNumber"
      :minimum="field.minimum"
      :maximum="field.maximum"
      :required="!sparse"
      :disabled
      @update:model-value="update"
    />
    <Input
      v-else-if="field.kind === 'integer' || field.kind === 'number'"
      :id
      type="number"
      :step="field.kind === 'number' ? 'any' : undefined"
      :min="field.minimum"
      :max="field.maximum"
      :model-value="number"
      :placeholder="scalarText(inherited)"
      :required="!sparse"
      :disabled
      @update:model-value="update"
    />
    <Input
      v-else-if="field.kind === 'secret'"
      :id
      type="password"
      :model-value="string"
      :placeholder="scalarText(inherited)"
      :required="field.required"
      autocomplete="off"
      :disabled
      @update:model-value="update"
    />
    <CheckedInput
      v-else-if="field.kind === 'string'"
      :id
      :rule="field.rule"
      :model-value="string"
      :placeholder="scalarText(inherited)"
      :required="field.required"
      autocomplete="off"
      :disabled
      @update:model-value="update"
    />
    <MultiTagSelect
      v-else-if="field.kind === 'multiselect'"
      :model-value="selectedList"
      :options="multiselectOptions"
      :label="words.label"
      :disabled="disabled || inheriting"
      @update:model-value="update"
    />
    <EntriesEditor
      v-else-if="field.kind === 'list' || field.kind === 'map'"
      :model-value="entries"
      :label="words.label"
      :pairs="field.kind === 'map'"
      :numeric="field.numeric"
      :key-options
      :disabled="disabled || inheriting"
      @update:model-value="update"
    />
    <ObjectList
      v-else-if="field.kind === 'objects'"
      :model-value="objects"
      :schema="field.schema!"
      :root
      :def="field.def"
      :rows="field.rows"
      :text
      :label="words.label"
      :disabled="disabled || inheriting"
      @update:model-value="update"
    />
    <YamlEditor
      v-else
      :model-value="value"
      :label="words.label"
      :readonly="disabled || inheriting"
      @update:model-value="update"
    />
    <FieldDescription v-if="words.hint">{{ words.hint }}</FieldDescription>
  </Field>
</template>
