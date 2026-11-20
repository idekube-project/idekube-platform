<script setup lang="ts">
import { X } from 'lucide-vue-next'
import {
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogOverlay,
  DialogPortal,
  DialogRoot,
  DialogTitle,
} from 'reka-ui'
import { useI18n } from 'vue-i18n'

const open = defineModel<boolean>('open', { required: true })
const { side = 'center' } = defineProps<{
  title: string
  description?: string
  side?: 'center' | 'right' | 'left'
}>()

const { t } = useI18n()

const layouts = {
  center:
    'z-50 top-1/2 left-1/2 max-h-[calc(100dvh-2rem)] w-[calc(100vw-2rem)] max-w-lg -translate-1/2 rounded-xl border',
  right: 'z-40 inset-y-0 right-0 w-full max-w-xl border-l',
  left: 'z-40 inset-y-0 left-0 w-64 border-r',
}
</script>

<template>
  <DialogRoot v-model:open="open">
    <DialogPortal>
      <DialogOverlay
        class="fixed inset-0 bg-black/50"
        :class="side === 'center' ? 'z-50' : 'z-40'"
      />
      <DialogContent
        class="border-border bg-card fixed flex flex-col shadow-lg"
        :class="layouts[side]"
        :aria-describedby="description ? undefined : ''"
      >
        <header v-if="side !== 'left'" class="flex items-start gap-4 px-5 pt-5 pb-1">
          <div class="min-w-0 flex-1">
            <DialogTitle class="truncate text-base font-semibold">{{ title }}</DialogTitle>
            <DialogDescription v-if="description" class="text-muted-foreground mt-1 text-sm">
              {{ description }}
            </DialogDescription>
          </div>
          <DialogClose
            class="text-muted-foreground hover:bg-accent hover:text-foreground -mt-1 -mr-2 flex size-8 items-center justify-center rounded-md"
            :aria-label="t('common.close')"
          >
            <X class="size-4" />
          </DialogClose>
        </header>
        <DialogTitle v-else class="sr-only">{{ title }}</DialogTitle>
        <div class="min-h-0 flex-1 overflow-y-auto" :class="side !== 'left' && 'px-5 py-4'">
          <slot />
        </div>
      </DialogContent>
    </DialogPortal>
  </DialogRoot>
</template>
