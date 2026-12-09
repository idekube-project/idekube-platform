<script setup lang="ts">
import { CircleAlert } from 'lucide-vue-next'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Button } from '@/components/ui/button'
import { DialogFooter } from '@/components/ui/dialog'
import Modal from './Modal.vue'

const open = defineModel<boolean>('open', { required: true })
const props = defineProps<{
  title: string
  description?: string
  action: string
  loading: boolean
  disabled?: boolean
  dirty?: boolean
  error?: string
}>()
defineEmits<{ submit: [] }>()

const { t } = useI18n()

const modalOpen = computed({
  get: () => open.value,
  set: (value: boolean) => {
    if (!value && props.loading) return
    open.value = value
  },
})
</script>

<template>
  <Modal v-model:open="modalOpen" :title :description :persistent="dirty || loading">
    <form class="space-y-4" @submit.prevent="$emit('submit')">
      <div
        v-if="$slots.error || error"
        role="alert"
        class="bg-destructive/10 text-destructive flex items-start gap-2 rounded-lg border border-current/20 px-3 py-2 text-sm"
      >
        <CircleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
        <div class="min-w-0 flex-1">
          <slot name="error">{{ error }}</slot>
        </div>
      </div>
      <slot />
      <DialogFooter class="pt-2">
        <Button variant="outline" :disabled="loading" @click="open = false">
          {{ t('common.cancel') }}
        </Button>
        <Button type="submit" :loading :disabled>{{ action }}</Button>
      </DialogFooter>
    </form>
  </Modal>
</template>
