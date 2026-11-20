<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { buttonVariants } from '@/components/ui/button'
import { confirmRequest } from '@/composables/confirm'

const { t } = useI18n()

function settle(confirmed: boolean) {
  confirmRequest.value?.resolve(confirmed)
  confirmRequest.value = undefined
}
</script>

<template>
  <AlertDialog :open="!!confirmRequest" @update:open="(open) => open || settle(false)">
    <AlertDialogContent v-if="confirmRequest">
      <AlertDialogHeader>
        <AlertDialogTitle>{{ confirmRequest.title }}</AlertDialogTitle>
        <AlertDialogDescription class="whitespace-pre-line">
          {{ confirmRequest.body }}
        </AlertDialogDescription>
      </AlertDialogHeader>
      <AlertDialogFooter>
        <AlertDialogCancel>{{ t('common.cancel') }}</AlertDialogCancel>
        <AlertDialogAction
          :class="buttonVariants({ variant: 'destructive' })"
          @click="settle(true)"
        >
          {{ confirmRequest.action }}
        </AlertDialogAction>
      </AlertDialogFooter>
    </AlertDialogContent>
  </AlertDialog>
</template>
