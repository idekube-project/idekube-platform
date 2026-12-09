<script setup lang="ts">
import { LoaderCircle } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { setTokens } from '@/api/auth'
import { ApiError, api, unwrap } from '@/api/client'
import { safeNext } from '@/router'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()

const ticket = typeof route.query.ticket === 'string' ? route.query.ticket.trim() : ''
if (!ticket) {
  void router.replace({ name: 'login', query: { error: 'oidc_state' } })
} else {
  unwrap(api.POST('/v1/auth/exchange', { body: { ticket } })).then(
    (tokens) => {
      setTokens(tokens)
      void router.replace(safeNext(route.query.next))
    },
    (error) =>
      void router.replace({
        name: 'login',
        query: { error: error instanceof ApiError ? error.code : 'network' },
      }),
  )
}
</script>

<template>
  <div class="text-muted-foreground flex min-h-dvh items-center justify-center gap-2" role="status">
    <LoaderCircle class="size-4 animate-spin" aria-hidden="true" />{{ t('auth.signingIn') }}
  </div>
</template>
