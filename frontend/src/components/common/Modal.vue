<script setup lang="ts">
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
defineProps<{ title: string; description?: string; side?: 'center' | 'right' }>()
</script>

<!-- A titled panel over the page: a dialog, or a sheet from the right for
     details that are read beside the list they came from. -->
<template>
  <Sheet v-if="side === 'right'" v-model:open="open">
    <SheetContent class="w-full gap-0 sm:max-w-xl" :aria-describedby="description ? undefined : ''">
      <SheetHeader>
        <SheetTitle class="truncate pr-6">{{ title }}</SheetTitle>
        <SheetDescription v-if="description">{{ description }}</SheetDescription>
      </SheetHeader>
      <div class="min-h-0 flex-1 overflow-y-auto px-4 pb-6"><slot /></div>
    </SheetContent>
  </Sheet>
  <Dialog v-else v-model:open="open">
    <DialogContent :aria-describedby="description ? undefined : ''">
      <DialogHeader>
        <DialogTitle>{{ title }}</DialogTitle>
        <DialogDescription v-if="description">{{ description }}</DialogDescription>
      </DialogHeader>
      <div><slot /></div>
    </DialogContent>
  </Dialog>
</template>
