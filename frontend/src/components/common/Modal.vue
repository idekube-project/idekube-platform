<script setup lang="ts">
import { computed } from 'vue'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'

const open = defineModel<boolean>('open', { required: true })
const props = defineProps<{
  title: string
  description?: string
  side?: 'center' | 'right'
  size?: 'md' | 'lg' | 'xl'
  persistent?: boolean
}>()

const width = computed(() => {
  if (props.size === 'xl') return 'sm:max-w-3xl'
  if (props.size === 'lg') return 'sm:max-w-2xl'
  return undefined
})

function guardDismiss(event: Event) {
  if (props.persistent) event.preventDefault()
}
</script>

<!-- A titled panel over the page: a dialog, or a sheet from the right for
     details that are read beside the list they came from. -->
<template>
  <Sheet v-if="side === 'right'" v-model:open="open">
    <SheetContent
      class="w-full gap-0 sm:max-w-xl"
      :aria-describedby="description ? undefined : ''"
      @interact-outside="guardDismiss"
      @escape-key-down="guardDismiss"
    >
      <SheetHeader>
        <SheetTitle class="truncate pr-6">{{ title }}</SheetTitle>
        <SheetDescription v-if="description">{{ description }}</SheetDescription>
      </SheetHeader>
      <div class="min-h-0 flex-1 overflow-y-auto px-4 pb-6"><slot /></div>
    </SheetContent>
  </Sheet>
  <Dialog v-else v-model:open="open">
    <DialogContent
      :class="width"
      :aria-describedby="description ? undefined : ''"
      @interact-outside="guardDismiss"
      @escape-key-down="guardDismiss"
    >
      <DialogHeader class="min-w-0">
        <DialogTitle>{{ title }}</DialogTitle>
        <DialogDescription v-if="description">{{ description }}</DialogDescription>
      </DialogHeader>
      <div class="min-w-0"><slot /></div>
    </DialogContent>
  </Dialog>
</template>
