<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'

const open = defineModel<boolean>('open', { required: true })
defineProps<{
  title: string
  description?: string
  action: string
  loading: boolean
  disabled?: boolean
}>()
defineEmits<{ submit: [] }>()

const { t } = useI18n()
</script>

<template>
  <Dialog v-model:open="open">
    <DialogContent :aria-describedby="description ? undefined : ''">
      <DialogHeader>
        <DialogTitle>{{ title }}</DialogTitle>
        <DialogDescription v-if="description">{{ description }}</DialogDescription>
      </DialogHeader>
      <form class="space-y-4" @submit.prevent="$emit('submit')">
        <slot />
        <DialogFooter class="pt-2">
          <Button variant="outline" @click="open = false">{{ t('common.cancel') }}</Button>
          <Button type="submit" :loading :disabled>{{ action }}</Button>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
</template>
