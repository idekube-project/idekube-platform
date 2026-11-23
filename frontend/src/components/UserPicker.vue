<script setup lang="ts">
import { keepPreviousData, useQuery } from '@tanstack/vue-query'
import { X } from 'lucide-vue-next'
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { apiQuery } from '@/api/query'
import { Checkbox } from '@/components/ui/checkbox'
import OptionSelect from '@/components/common/OptionSelect.vue'
import SearchInput from '@/components/common/SearchInput.vue'

/** A person chosen, with what they are shown as. */
export interface Picked {
  id: string
  label: string
}

// People are found as on the Users page: by name, role or tag, a page at a
// time; those chosen stay chosen across searches.
const picked = defineModel<Picked[]>({ required: true })
const { t } = useI18n()

const q = ref('')
const tag = ref('')
const { data: tags } = useQuery({ ...apiQuery('/v1/users/tags') })
const { data: found, isFetching } = useQuery({
  ...apiQuery('/v1/users', () => ({
    params: { query: { q: q.value, tag: tag.value ? [tag.value] : undefined, limit: 50 } },
  })),
  placeholderData: keepPreviousData,
})
const people = computed(() =>
  (found.value?.items ?? []).map(({ id, username, display_name }) => ({
    id,
    label: display_name ? `${display_name} (${username})` : username,
  })),
)
const chosen = (id: string) => picked.value.some((p) => p.id === id)
function toggle(person: Picked, on: boolean | 'indeterminate') {
  picked.value =
    on === true ? [...picked.value, person] : picked.value.filter((p) => p.id !== person.id)
}
// Every person the search shows, as on the Users page.
const all = computed(() =>
  people.value.length && people.value.every((p) => chosen(p.id))
    ? true
    : people.value.some((p) => chosen(p.id))
      ? 'indeterminate'
      : false,
)
function toggleAll() {
  const shown = new Set(people.value.map(({ id }) => id))
  picked.value =
    all.value === true
      ? picked.value.filter(({ id }) => !shown.has(id))
      : [...picked.value, ...people.value.filter(({ id }) => !chosen(id))]
}
</script>

<template>
  <div class="space-y-2">
    <div class="flex gap-2">
      <SearchInput v-model="q" class="flex-1" :placeholder="t('user.search')" />
      <OptionSelect
        v-model="tag"
        class="w-40"
        :aria-label="t('user.tags')"
        :options="[
          { value: '', label: t('user.anyTag') },
          ...(tags ?? []).map(({ tag: name }) => ({ value: name, label: name })),
        ]"
      />
    </div>
    <div class="border-border rounded-md border">
      <label
        v-if="people.length"
        class="border-border text-muted-foreground flex h-8 items-center gap-2.5 border-b px-3 text-xs"
      >
        <Checkbox :model-value="all" @update:model-value="toggleAll" />
        {{ t('user.pickShown', { n: people.length }) }}
      </label>
      <ul class="max-h-48 overflow-y-auto p-1">
        <li v-for="person in people" :key="person.id">
          <label class="hover:bg-accent flex h-8 items-center gap-2.5 rounded px-2">
            <Checkbox
              :model-value="chosen(person.id)"
              @update:model-value="toggle(person, $event)"
            />
            <span class="truncate">{{ person.label }}</span>
          </label>
        </li>
        <li v-if="!people.length && !isFetching" class="text-muted-foreground px-2 py-1.5">
          {{ t('user.noneFound') }}
        </li>
      </ul>
    </div>
    <ul v-if="picked.length" class="flex max-h-24 flex-wrap gap-1.5 overflow-y-auto">
      <li
        v-for="person in picked"
        :key="person.id"
        class="bg-muted flex items-center gap-1 rounded-full py-0.5 pr-1 pl-2.5 text-xs"
      >
        {{ person.label }}
        <button
          type="button"
          class="hover:bg-accent rounded-full p-0.5"
          :aria-label="t('common.remove')"
          @click="toggle(person, false)"
        >
          <X class="size-3" />
        </button>
      </li>
    </ul>
  </div>
</template>
