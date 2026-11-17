<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import Button from './Button.vue'
import Dialog from './Dialog.vue'

const open = defineModel<boolean>('open', { required: true })
defineProps<{ title: string; description?: string; action: string; loading: boolean }>()
defineEmits<{ submit: [] }>()

const { t } = useI18n()
</script>

<template>
  <Dialog v-model:open="open" :title :description>
    <form class="space-y-4" @submit.prevent="$emit('submit')">
      <slot />
      <footer class="flex justify-end gap-2 pt-2">
        <Button @click="open = false">{{ t('common.cancel') }}</Button>
        <Button type="submit" variant="primary" :loading>{{ action }}</Button>
      </footer>
    </form>
  </Dialog>
</template>
