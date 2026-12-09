<script setup lang="ts">
import { ArrowDown, ArrowUp, Pencil, Plus, Trash2 } from 'lucide-vue-next'
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import CheckedInput from '@/components/common/CheckedInput.vue'
import IconButton from '@/components/common/IconButton.vue'
import Modal from '@/components/common/Modal.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  Item,
  ItemActions,
  ItemContent,
  ItemDescription,
  ItemGroup,
  ItemSeparator,
  ItemTitle,
} from '@/components/ui/item'
import { Switch } from '@/components/ui/switch'
import { confirm } from '@/composables/confirm'
import { blank, clone, fields, type JsonSchema } from '@/lib/schemaForm'
import SchemaForm from './SchemaForm.vue'
import type { FieldText } from './text'
import UnitInput from './UnitInput.vue'

type Row = Record<string, unknown>
const model = defineModel<Row[]>({ required: true })
const props = defineProps<{
  schema: JsonSchema
  root: JsonSchema
  def?: string
  // Few and flat: edited in rows, in place.
  rows?: boolean
  text: FieldText
  label: string
  disabled?: boolean
}>()

const { t } = useI18n()
const columns = computed(() => fields(props.schema, props.root))
const word = (key: string) => props.text(key, props.def).label
const cell = (item: Row, key: string) => item[key] as string | number

// An item is named by its title, else by its name.
const title = (item: Row) =>
  String(item.title || item.display_name || item.name || item.key || '') || t('form.untitled')
const subtitle = (item: Row) =>
  (item.title || item.display_name) && item.name ? String(item.name) : undefined

function put(index: number, item: Row) {
  const next = [...model.value]
  next[index] = item
  model.value = next
}
async function remove(index: number) {
  const item = model.value[index]
  if (!item) return
  const confirmed = await confirm({
    title: t('form.removeItemTitle', { name: title(item) }),
    body: t('form.removeItemBody'),
    action: t('form.remove'),
  })
  if (confirmed) model.value = model.value.filter((_, i) => i !== index)
}
function move(index: number, by: number) {
  const next = [...model.value]
  const [item] = next.splice(index, 1)
  next.splice(index + by, 0, item!)
  model.value = next
}

// What the sheet edits: a copy, applied on save.
const editing = ref<{ index: number; item: Row }>()
const open = computed({
  get: () => !!editing.value,
  set: (value) => value || (editing.value = undefined),
})
function add() {
  const item = blank(props.schema, props.root)
  if (props.rows) model.value = [...model.value, item]
  else editing.value = { index: model.value.length, item }
}
function apply() {
  put(editing.value!.index, editing.value!.item)
  editing.value = undefined
}
</script>

<template>
  <div class="space-y-2">
    <div v-if="rows && model.length" class="space-y-2" role="group" :aria-label="label">
      <div class="text-muted-foreground flex gap-2 text-xs">
        <span v-for="column in columns" :key="column.key" class="min-w-0 flex-1">
          {{ word(column.key) }}
        </span>
        <span v-if="!disabled" class="w-8" />
      </div>
      <div v-for="(item, index) in model" :key="index" class="flex items-center gap-2">
        <div v-for="column in columns" :key="column.key" class="min-w-0 flex-1">
          <OptionSelect
            v-if="column.kind === 'enum'"
            :model-value="String(item[column.key] ?? '')"
            :options="
              column.options.map((value) => ({
                value,
                label: text(column.key, def).option?.(value) ?? value,
              }))
            "
            :aria-label="word(column.key)"
            :disabled
            @update:model-value="(v) => put(index, { ...item, [column.key]: v })"
          />
          <Switch
            v-else-if="column.kind === 'boolean'"
            :model-value="Boolean(item[column.key])"
            :aria-label="word(column.key)"
            :disabled
            @update:model-value="(v) => put(index, { ...item, [column.key]: v })"
          />
          <UnitInput
            v-else-if="column.unit"
            :model-value="cell(item, column.key) as number"
            :unit="column.unit"
            :of="word(column.key)"
            :minimum="column.minimum"
            :aria-label="word(column.key)"
            required
            :disabled
            @update:model-value="(v) => put(index, { ...item, [column.key]: v })"
          />
          <CheckedInput
            v-else-if="column.kind === 'string'"
            :rule="column.rule"
            :model-value="cell(item, column.key) as string"
            :aria-label="word(column.key)"
            :required="column.required"
            :disabled
            @update:model-value="(v) => put(index, { ...item, [column.key]: v })"
          />
          <Input
            v-else
            :type="column.kind === 'integer' || column.kind === 'number' ? 'number' : 'text'"
            :step="column.kind === 'number' ? 'any' : undefined"
            :min="column.minimum"
            :model-value="cell(item, column.key)"
            :aria-label="word(column.key)"
            :required="column.kind === 'integer' || column.kind === 'number' || column.required"
            :disabled
            @update:model-value="(v) => put(index, { ...item, [column.key]: v })"
          />
        </div>
        <IconButton v-if="!disabled" :label="t('form.remove')" @click="remove(index)">
          <Trash2 />
        </IconButton>
      </div>
    </div>

    <ItemGroup v-else-if="model.length" class="rounded-md border" role="list" :aria-label="label">
      <template v-for="(item, index) in model" :key="index">
        <ItemSeparator v-if="index" />
        <Item size="sm" role="listitem">
          <ItemContent class="min-w-0">
            <ItemTitle class="truncate">{{ title(item) }}</ItemTitle>
            <ItemDescription v-if="subtitle(item)" class="font-mono text-xs">
              {{ subtitle(item) }}
            </ItemDescription>
          </ItemContent>
          <ItemActions v-if="!disabled" class="gap-0.5">
            <IconButton v-if="index" :label="t('form.moveUp')" @click="move(index, -1)"
              ><ArrowUp
            /></IconButton>
            <IconButton
              v-if="index < model.length - 1"
              :label="t('form.moveDown')"
              @click="move(index, 1)"
              ><ArrowDown
            /></IconButton>
            <IconButton :label="t('common.edit')" @click="editing = { index, item: clone(item) }">
              <Pencil />
            </IconButton>
            <IconButton :label="t('form.remove')" @click="remove(index)"><Trash2 /></IconButton>
          </ItemActions>
        </Item>
      </template>
    </ItemGroup>

    <p v-else class="text-muted-foreground text-sm">
      {{ disabled ? t('form.none') : t('form.emptyList') }}
    </p>

    <Button v-if="!disabled" variant="outline" size="sm" @click="add">
      <Plus />{{ t('form.add') }}
    </Button>

    <Modal v-model:open="open" side="right" :title="editing ? title(editing.item) : label">
      <form v-if="editing" class="space-y-6" @submit.prevent="apply">
        <SchemaForm v-model="editing.item" :schema :root :def :text />
        <footer class="flex justify-end gap-2">
          <Button variant="outline" @click="editing = undefined">{{ t('common.cancel') }}</Button>
          <Button type="submit">{{ t('form.apply') }}</Button>
        </footer>
      </form>
    </Modal>
  </div>
</template>
