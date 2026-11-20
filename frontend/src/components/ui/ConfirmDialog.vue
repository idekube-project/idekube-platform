<script setup lang="ts">
import {
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogOverlay,
  AlertDialogPortal,
  AlertDialogRoot,
  AlertDialogTitle,
} from 'reka-ui'
import { useI18n } from 'vue-i18n'
import { confirmRequest } from '@/composables/confirm'
import Button from './Button.vue'

const { t } = useI18n()

function settle(confirmed: boolean) {
  confirmRequest.value?.resolve(confirmed)
  confirmRequest.value = undefined
}
</script>

<template>
  <AlertDialogRoot :open="!!confirmRequest" @update:open="(open) => open || settle(false)">
    <AlertDialogPortal>
      <AlertDialogOverlay class="fixed inset-0 z-50 bg-black/50" />
      <AlertDialogContent
        v-if="confirmRequest"
        class="border-border bg-card fixed top-1/2 left-1/2 z-50 w-[calc(100vw-2rem)] max-w-md -translate-1/2 rounded-xl border p-5 shadow-lg"
      >
        <AlertDialogTitle class="text-base font-semibold">{{
          confirmRequest.title
        }}</AlertDialogTitle>
        <AlertDialogDescription class="text-muted-foreground mt-2 text-sm whitespace-pre-line">
          {{ confirmRequest.body }}
        </AlertDialogDescription>
        <footer class="mt-5 flex justify-end gap-2">
          <AlertDialogCancel as-child>
            <Button>{{ t('common.cancel') }}</Button>
          </AlertDialogCancel>
          <Button variant="danger" @click="settle(true)">{{ confirmRequest.action }}</Button>
        </footer>
      </AlertDialogContent>
    </AlertDialogPortal>
  </AlertDialogRoot>
</template>
