<script setup lang="ts">
import { CircleAlert } from 'lucide-vue-next'
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  AlertDialog,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Button } from '@/components/ui/button'
import { confirmRequest } from '@/composables/confirm'
import { errorText } from '@/i18n/errors'

const { t } = useI18n()
const busy = ref(false)
const error = ref('')

watch(confirmRequest, () => {
  busy.value = false
  error.value = ''
})

function cancel() {
  if (busy.value) return
  const req = confirmRequest.value
  if (!req) return
  confirmRequest.value = undefined
  req.resolve(false)
}

async function accept() {
  const req = confirmRequest.value
  if (!req || busy.value) return
  if (!req.onConfirm) {
    confirmRequest.value = undefined
    req.resolve(true)
    return
  }
  busy.value = true
  error.value = ''
  try {
    await req.onConfirm()
    if (confirmRequest.value === req) {
      confirmRequest.value = undefined
      req.resolve(true)
    }
  } catch (err) {
    if (confirmRequest.value === req) {
      error.value = errorText(err)
      busy.value = false
    }
  }
}

function guardEscape(event: Event) {
  if (busy.value) event.preventDefault()
}
</script>

<template>
  <AlertDialog :open="!!confirmRequest" @update:open="(open) => open || cancel()">
    <AlertDialogContent v-if="confirmRequest" @escape-key-down="guardEscape">
      <AlertDialogHeader>
        <AlertDialogTitle>{{ confirmRequest.title }}</AlertDialogTitle>
        <AlertDialogDescription class="whitespace-pre-line">
          {{ confirmRequest.body }}
        </AlertDialogDescription>
      </AlertDialogHeader>
      <div
        v-if="error"
        role="alert"
        class="bg-destructive/10 text-destructive flex items-start gap-2 rounded-lg border border-current/20 px-3 py-2 text-sm"
      >
        <CircleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
        <p class="min-w-0 flex-1">{{ error }}</p>
      </div>
      <AlertDialogFooter>
        <AlertDialogCancel :disabled="busy">{{ t('common.cancel') }}</AlertDialogCancel>
        <!-- Not an AlertDialogAction: closing first, it would settle as cancelled. -->
        <Button
          :variant="confirmRequest.tone === 'default' ? 'default' : 'destructive'"
          :loading="busy"
          @click="accept"
        >
          {{ confirmRequest.action }}
        </Button>
      </AlertDialogFooter>
    </AlertDialogContent>
  </AlertDialog>
</template>
