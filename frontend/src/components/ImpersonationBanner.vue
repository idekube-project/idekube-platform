<script setup lang="ts">
import { VenetianMask } from 'lucide-vue-next'
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { logout } from '@/api/auth'
import { Button } from '@/components/ui/button'
import { useMe } from '@/composables/me'
import { dateTime } from '@/lib/format'

// Who acts as the account, on every page while they do, with the way back.
const { t, locale } = useI18n()
const { me } = useMe()
const stopping = ref(false)
async function stop() {
  if (stopping.value) return
  stopping.value = true
  try {
    await logout()
  } finally {
    stopping.value = false
  }
}
</script>

<template>
  <p
    v-if="me?.impersonator"
    class="bg-warning/10 text-warning flex flex-wrap items-center gap-x-3 gap-y-1 border-b px-4 py-2 text-sm lg:px-6"
    role="status"
  >
    <VenetianMask class="size-4 shrink-0" aria-hidden="true" />
    <span class="flex-1">
      {{
        t('impersonation.acting', {
          user: me.username,
          by: me.impersonator.username,
          until: dateTime(me.impersonator.until, locale),
        })
      }}
    </span>
    <Button size="xs" variant="outline" :loading="stopping" @click="stop">
      {{ t('impersonation.stop') }}
    </Button>
  </p>
</template>
