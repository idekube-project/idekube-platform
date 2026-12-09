<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { ArrowLeft, CheckCircle2, CircleAlert, Terminal, XCircle } from 'lucide-vue-next'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { ApiError, api, unwrap } from '@/api/client'
import { apiQuery } from '@/api/query'
import FormField from '@/components/common/FormField.vue'
import State from '@/components/common/State.vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { useAction } from '@/composables/action'
import { useMe } from '@/composables/me'
import { reauthenticated } from '@/composables/reauth'
import { errorText } from '@/i18n/errors'
import { dateTime, relativeTime } from '@/lib/format'

const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const { me } = useMe()
const impersonating = computed(() => !!me.value?.impersonator)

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
  enabled: () => activeCode.value.length > 0 && outcome.value === null && !impersonating.value,
  retry: false,
})

const isImpersonatingError = computed(
  () => prompt.error.value instanceof ApiError && prompt.error.value.code === 'impersonating',
)
const isInvalidCodeError = computed(
  () => prompt.error.value instanceof ApiError && prompt.error.value.code === 'device_code_invalid',
)

function lookup() {
  const cleaned = codeInput.value.trim().toUpperCase()
  if (!cleaned) return
  void router.replace({ query: { code: cleaned } })
}

function changeCode() {
  outcome.value = null
  codeInput.value = ''
  void router.replace({ query: {} })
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
    >
      <div class="flex flex-wrap justify-center gap-2">
        <Button as-child>
          <RouterLink :to="{ name: 'profile', query: { tab: 'developer' } }">
            {{ t('device.viewTokens') }}
          </RouterLink>
        </Button>
        <Button variant="outline" as-child>
          <RouterLink to="/">{{ t('device.goHome') }}</RouterLink>
        </Button>
      </div>
    </State>
    <State
      v-else-if="outcome === 'denied'"
      :icon="XCircle"
      :title="t('device.deniedTitle')"
      :body="t('device.deniedBody')"
    >
      <div class="flex flex-wrap justify-center gap-2">
        <Button variant="outline" @click="changeCode">{{ t('device.tryAnother') }}</Button>
        <Button variant="ghost" as-child>
          <RouterLink to="/">{{ t('device.goHome') }}</RouterLink>
        </Button>
      </div>
    </State>
    <section v-else class="border-border bg-card space-y-5 rounded-xl border p-6">
      <header class="flex items-center gap-3">
        <Terminal class="text-primary size-6 shrink-0" aria-hidden="true" />
        <div>
          <h1 class="text-lg font-semibold">{{ t('device.title') }}</h1>
          <p class="text-muted-foreground text-sm">{{ t('device.hint') }}</p>
        </div>
      </header>

      <State
        v-if="impersonating"
        :icon="CircleAlert"
        tone="danger"
        :title="t('device.impersonatingTitle')"
        :body="t('errors.impersonating')"
      >
        <Button variant="outline" size="sm" as-child>
          <RouterLink to="/">{{ t('device.goHome') }}</RouterLink>
        </Button>
      </State>

      <form v-else-if="!activeCode" class="space-y-4" @submit.prevent="lookup">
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

      <div
        v-else-if="prompt.isPending.value && !prompt.data.value"
        class="space-y-3"
        aria-busy="true"
      >
        <Skeleton class="h-32 w-full rounded-lg" />
        <div class="flex justify-end gap-2">
          <Skeleton class="h-9 w-20 rounded-md" />
          <Skeleton class="h-9 w-24 rounded-md" />
        </div>
      </div>

      <State
        v-else-if="prompt.error.value"
        :icon="CircleAlert"
        tone="danger"
        :title="
          isImpersonatingError
            ? t('device.impersonatingTitle')
            : isInvalidCodeError
              ? t('device.invalidTitle')
              : t('table.loadFailed')
        "
        :body="errorText(prompt.error.value)"
      >
        <div class="flex flex-wrap justify-center gap-2">
          <Button
            v-if="!isImpersonatingError && !isInvalidCodeError"
            variant="outline"
            size="sm"
            :loading="prompt.isFetching.value"
            @click="prompt.refetch()"
          >
            {{ t('common.retry') }}
          </Button>
          <Button v-if="!isImpersonatingError" variant="outline" size="sm" @click="changeCode">
            {{ t('device.tryAnother') }}
          </Button>
          <Button v-else variant="outline" size="sm" as-child>
            <RouterLink to="/">{{ t('device.goHome') }}</RouterLink>
          </Button>
        </div>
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
          <div class="flex justify-between gap-4">
            <span class="text-muted-foreground">{{ t('device.tokenLifetime') }}</span>
            <span>
              {{
                prompt.data.value.expires_in_days != null
                  ? t('device.expiresInDays', prompt.data.value.expires_in_days)
                  : t('profile.noExpiry')
              }}
            </span>
          </div>
          <div class="flex justify-between gap-4">
            <span class="text-muted-foreground">{{ t('device.requestExpires') }}</span>
            <time
              :datetime="prompt.data.value.expires_at"
              :title="dateTime(prompt.data.value.expires_at, locale)"
            >
              {{ relativeTime(prompt.data.value.expires_at, locale) }}
            </time>
          </div>
        </div>

        <footer class="flex flex-wrap items-center gap-2">
          <Button
            variant="ghost"
            size="sm"
            class="mr-auto"
            :disabled="approve.isPending.value || deny.isPending.value"
            @click="changeCode"
          >
            <ArrowLeft />{{ t('device.changeCode') }}
          </Button>
          <Button
            variant="outline"
            :loading="deny.isPending.value"
            :disabled="approve.isPending.value"
            @click="deny.mutate()"
          >
            {{ t('device.deny') }}
          </Button>
          <Button
            :loading="approve.isPending.value"
            :disabled="deny.isPending.value"
            @click="approve.mutate()"
          >
            {{ t('device.approve') }}
          </Button>
        </footer>
      </div>
    </section>
  </div>
</template>
