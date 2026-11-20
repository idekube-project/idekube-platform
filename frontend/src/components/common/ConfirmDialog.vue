<script setup lang="ts">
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
        <!-- Not an AlertDialogAction: closing first, it would settle as cancelled. -->
        <Button variant="destructive" @click="settle(true)">{{ confirmRequest.action }}</Button>
      </AlertDialogFooter>
    </AlertDialogContent>
  </AlertDialog>
</template>
