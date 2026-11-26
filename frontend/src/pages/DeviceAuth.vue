<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { CheckCircle2, CircleAlert, Terminal, XCircle } from 'lucide-vue-next'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { api, unwrap } from '@/api/client'
import { apiQuery } from '@/api/query'
import FormField from '@/components/common/FormField.vue'
import State from '@/components/common/State.vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { useAction } from '@/composables/action'
import { reauthenticated } from '@/composables/reauth'
import { errorText } from '@/i18n/errors'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()

const codeInput = ref(String(route.query.code ?? ''))
const activeCode = computed(() => String(route.query.code ?? '').trim())
const outcome = ref<'approved' | 'denied' | null>(null)

watch(
  () => route.query.code,
  (val) => {
    codeInput.value = String(val ?? '')
    outcome.value = null
  },
)

const prompt = useQuery({
  ...apiQuery('/v1/auth/device/{user_code}', () => ({
    params: { path: { user_code: activeCode.value } },
  })),
  enabled: () => activeCode.value.length > 0 && outcome.value === null,
  retry: false,
})

function lookup() {
  const cleaned = codeInput.value.trim().toUpperCase()
  if (!cleaned) return
  router.replace({ query: { code: cleaned } })
}

const approve = useAction(
  () =>
    reauthenticated(() =>
      unwrap(
        api.POST('/v1/auth/device/{user_code}/approve', {
          params: { path: { user_code: activeCode.value } },
          body: {},
        }),
      ),
    ).then(() => {
      outcome.value = 'approved'
    }),
  { invalidate: ['users'] },
)

const deny = useAction(
  () =>
    unwrap(
      api.POST('/v1/auth/device/{user_code}/deny', {
        params: { path: { user_code: activeCode.value } },
      }),
    ).then(() => {
      outcome.value = 'denied'
    }),
  { invalidate: [] },
)
</script>

<template>
  <div class="mx-auto max-w-lg py-8">
    <State
      v-if="outcome === 'approved'"
      :icon="CheckCircle2"
      :title="t('device.approvedTitle')"
      :body="t('device.approvedBody')"
    />
    <State
      v-else-if="outcome === 'denied'"
      :icon="XCircle"
      :title="t('device.deniedTitle')"
      :body="t('device.deniedBody')"
    />
    <section v-else class="border-border bg-card space-y-5 rounded-xl border p-6">
      <header class="flex items-center gap-3">
        <Terminal class="text-primary size-6 shrink-0" aria-hidden="true" />
        <div>
          <h1 class="text-lg font-semibold">{{ t('device.title') }}</h1>
          <p class="text-muted-foreground text-sm">{{ t('device.hint') }}</p>
        </div>
      </header>

      <form v-if="!activeCode" class="space-y-4" @submit.prevent="lookup">
        <FormField :label="t('device.codeLabel')">
          <Input
            v-model="codeInput"
            required
            placeholder="ABCD-1234"
            class="font-mono tracking-wider uppercase"
          />
        </FormField>
        <div class="flex justify-end">
          <Button type="submit">{{ t('device.continue') }}</Button>
        </div>
      </form>

      <State
        v-else-if="prompt.error.value"
        :icon="CircleAlert"
        tone="danger"
        :title="t('device.invalidTitle')"
        :body="errorText(prompt.error.value)"
      >
        <Button variant="outline" size="sm" @click="router.replace({ query: {} })">
          {{ t('device.tryAnother') }}
        </Button>
      </State>

      <div v-else-if="prompt.data.value" class="space-y-4">
        <div class="bg-muted space-y-2 rounded-lg p-4 text-sm">
          <div class="flex justify-between gap-4">
            <span class="text-muted-foreground">{{ t('device.codeLabel') }}</span>
            <code class="font-mono font-semibold">{{ prompt.data.value.user_code }}</code>
          </div>
          <div class="flex justify-between gap-4">
            <span class="text-muted-foreground">{{ t('common.name') }}</span>
            <span class="font-medium">{{ prompt.data.value.name }}</span>
          </div>
          <div class="flex justify-between gap-4">
            <span class="text-muted-foreground">{{ t('audit.ip') }}</span>
            <code class="font-mono text-xs">{{ prompt.data.value.client_ip }}</code>
          </div>
          <div class="flex justify-between gap-4">
            <span class="text-muted-foreground">{{ t('profile.tokenAccess') }}</span>
            <span class="text-right font-mono text-xs">
              {{
                prompt.data.value.scopes.length
                  ? prompt.data.value.scopes.join(', ')
                  : t('profile.accessFull')
              }}
            </span>
          </div>
        </div>

        <footer class="flex justify-end gap-2">
          <Button variant="outline" :loading="deny.isPending.value" @click="deny.mutate()">
            {{ t('device.deny') }}
          </Button>
          <Button :loading="approve.isPending.value" @click="approve.mutate()">
            {{ t('device.approve') }}
          </Button>
        </footer>
      </div>
    </section>
  </div>
</template>
