<script setup lang="ts">
import { CircleAlert, CircleCheck, X } from 'lucide-vue-next'
import {
  ToastClose,
  ToastDescription,
  ToastProvider,
  ToastRoot,
  ToastTitle,
  ToastViewport,
} from 'reka-ui'
import { useI18n } from 'vue-i18n'
import { toast, toasts } from '@/composables/toast'

const { t } = useI18n()
</script>

<template>
  <ToastProvider :label="t('common.notification')">
    <ToastRoot
      v-for="item in toasts"
      :key="item.id"
      :duration="item.tone === 'error' ? 8000 : 4000"
      class="border-border bg-card flex items-start gap-3 rounded-lg border p-3.5 shadow-lg"
      @update:open="(open) => open || toast.dismiss(item.id)"
    >
      <CircleCheck
        v-if="item.tone === 'success'"
        class="text-primary mt-0.5 size-4 shrink-0"
        aria-hidden="true"
      />
      <CircleAlert v-else class="text-destructive mt-0.5 size-4 shrink-0" aria-hidden="true" />
      <div class="min-w-0 flex-1">
        <ToastTitle class="text-sm font-medium">{{ item.title }}</ToastTitle>
        <ToastDescription
          v-if="item.lines.length"
          class="text-muted-foreground mt-1 space-y-0.5 text-xs"
        >
          <p v-for="line in item.lines" :key="line" class="break-words">{{ line }}</p>
        </ToastDescription>
      </div>
      <ToastClose
        class="text-muted-foreground hover:text-foreground rounded"
        :aria-label="t('common.close')"
      >
        <X class="size-4" />
      </ToastClose>
    </ToastRoot>
    <ToastViewport
      class="fixed right-0 bottom-0 z-70 flex w-full max-w-sm flex-col gap-2 p-4 outline-none"
    />
  </ToastProvider>
</template>
