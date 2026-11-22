<script setup lang="ts">
import { X } from 'lucide-vue-next'
import { ref, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import { Badge } from '@/components/ui/badge'
import { Input } from '@/components/ui/input'

// Tags typed one at a time: Enter or a comma adds what is typed, and the
// tags known already are offered as it is typed.
const tags = defineModel<string[]>({ required: true })
defineProps<{ suggestions?: string[]; label?: string }>()

const { t } = useI18n()
const list = useId()
const typed = ref('')

function add() {
  const tag = typed.value.trim().replace(/,/g, '').slice(0, 32)
  if (tag && !tags.value.includes(tag)) tags.value = [...tags.value, tag]
  typed.value = ''
}
const remove = (tag: string) => (tags.value = tags.value.filter((kept) => kept !== tag))
</script>

<template>
  <div class="space-y-2">
    <ul v-if="tags.length" class="flex flex-wrap gap-1.5">
      <li v-for="tag in tags" :key="tag">
        <Badge variant="soft" class="gap-1 pr-1">
          {{ tag }}
          <button
            type="button"
            class="hover:bg-primary/15 rounded-sm p-0.5"
            :aria-label="t('tags.remove', { tag })"
            @click="remove(tag)"
          >
            <X class="size-3" aria-hidden="true" />
          </button>
        </Badge>
      </li>
    </ul>
    <Input
      v-model="typed"
      :aria-label="label"
      :list
      maxlength="32"
      :placeholder="t('tags.add')"
      @keydown.enter.prevent="add"
      @keydown="(event: KeyboardEvent) => event.key === ',' && (event.preventDefault(), add())"
      @blur="add"
    />
    <datalist :id="list">
      <option v-for="tag in suggestions ?? []" :key="tag" :value="tag" />
    </datalist>
  </div>
</template>
