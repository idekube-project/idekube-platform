<script setup lang="ts">
import {
  startAuthentication,
  type PublicKeyCredentialRequestOptionsJSON,
} from '@simplewebauthn/browser'
import { useMutation, useQuery } from '@tanstack/vue-query'
import { CircleAlert, KeyRound, LoaderCircle, Megaphone, X } from 'lucide-vue-next'
import { computed, reactive, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import {
  accounts,
  hasStoredSession,
  refresh,
  removeAccount,
  resumeAccount,
  sessionRestoreError,
  setTokens,
  signedIn,
  type Account,
} from '@/api/auth'
import { ApiError, api, unwrap, type Schemas } from '@/api/client'
import { metaQuery } from '@/api/query'
import AuthShell from '@/components/AuthShell.vue'
import Captcha from '@/components/Captcha.vue'
import FormField from '@/components/common/FormField.vue'
import Avatar from '@/components/profile/Avatar.vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { toast } from '@/composables/toast'
import { errorText } from '@/i18n/errors'
import { brandOf, mark } from '@/lib/brands'
import { safeNext } from '@/router'

const { t, te } = useI18n()
const route = useRoute()
const router = useRouter()
const {
  data: meta,
  isPending: metaPending,
  error: metaError,
  refetch: refetchMeta,
} = useQuery(metaQuery)

const next = computed(() => safeNext(route.query.next))
const title = computed(() =>
  meta.value?.system.site_name
    ? t('auth.title', { site: meta.value.system.site_name })
    : t('auth.signIn'),
)

watch(
  signedIn,
  (isSignedIn) => {
    if (!isSignedIn) return
    const code = route.query.error
    if (typeof code === 'string' && code) {
      toast.error(te(`errors.${code}`) ? t(`errors.${code}`) : t('auth.providerFailed', { code }))
    }
    void router.replace(next.value)
  },
  { immediate: true },
)

const isPasskeyCancelled = (err: unknown): boolean => {
  if (err instanceof DOMException) return true
  if (err instanceof Error) {
    if (err.name === 'NotAllowedError' || err.name === 'AbortError') return true
    if ('cause' in err && err.cause instanceof DOMException) return true
  }
  return false
}

type LoginStage =
  | { kind: 'credentials' }
  | { kind: 'mfa'; challenge: Schemas['MFAChallenge'] }

type BusyAction =
  | null
  | { kind: 'login' }
  | { kind: 'verify' }
  | { kind: 'passkey' }
  | { kind: 'retry_session' }
  | { kind: 'resume'; accountId: string }

const credentials = reactive({ username: '', password: '', captcha: '' })
// Human verification is shown always, or once the server asks for it after failed attempts.
const asked = ref(false)
const captcha = useTemplateRef<InstanceType<typeof Captcha>>('captcha')
const challenged = computed(
  () =>
    meta.value?.auth.captcha.provider !== 'off' &&
    (meta.value?.auth.captcha.mode === 'always' ||
      (meta.value?.auth.captcha.mode === 'failures' && asked.value)),
)
const stage = ref<LoginStage>({ kind: 'credentials' })
const busy = ref<BusyAction>(null)
const actionError = ref<string>('')
let stageSeq = 0

const challenge = computed(() => (stage.value.kind === 'mfa' ? stage.value.challenge : undefined))
const factor = reactive({ method: 'totp' as 'totp' | 'recovery', code: '' })
const methods = computed(() => challenge.value?.methods ?? [])
const anyBusy = computed(() => busy.value !== null)
const resumingId = computed(() => (busy.value?.kind === 'resume' ? busy.value.accountId : null))
const retryingSession = computed(() => busy.value?.kind === 'retry_session')

const verify = useMutation({
  mutationFn: async () => {
    const seq = stageSeq
    const ticket = challenge.value!.ticket
    busy.value = { kind: 'verify' }
    actionError.value = ''
    const tokens = await unwrap(
      api.POST('/v1/auth/mfa/verify', {
        body: { ticket, method: factor.method, code: factor.code },
      }),
    )
    return { seq, tokens }
  },
  onSuccess: ({ seq, tokens }) => {
    if (seq !== stageSeq) return
    setTokens(tokens)
  },
  onError: (failure) => {
    factor.code = ''
    actionError.value = errorText(failure)
  },
  onSettled: () => {
    if (busy.value?.kind === 'verify') busy.value = null
  },
})

const passkey = useMutation({
  mutationFn: async () => {
    const seq = stageSeq
    const ticket = challenge.value!.ticket
    busy.value = { kind: 'passkey' }
    actionError.value = ''
    const options = await unwrap(api.POST('/v1/auth/mfa/webauthn/options', { body: { ticket } }))
    const credential = await startAuthentication({
      optionsJSON: (options as { publicKey: PublicKeyCredentialRequestOptionsJSON }).publicKey,
    })
    const tokens = await unwrap(
      api.POST('/v1/auth/mfa/webauthn/verify', {
        body: { ticket, credential: credential as unknown as Record<string, unknown> },
      }),
    )
    return { seq, tokens }
  },
  onSuccess: ({ seq, tokens }) => {
    if (seq !== stageSeq) return
    setTokens(tokens)
  },
  onError: (failure) => {
    actionError.value = isPasskeyCancelled(failure)
      ? t('auth.passkeyCancelled')
      : errorText(failure)
  },
  onSettled: () => {
    if (busy.value?.kind === 'passkey') busy.value = null
  },
})

const login = useMutation({
  mutationFn: async () => {
    const seq = stageSeq
    busy.value = { kind: 'login' }
    actionError.value = ''
    const result = await unwrap(api.POST('/v1/auth/login', { body: credentials }))
    return { seq, result }
  },
  onError: (failure) => {
    if (failure instanceof ApiError && failure.code.startsWith('captcha_')) asked.value = true
    actionError.value = errorText(failure)
  },
  // A token is good for one attempt.
  onSettled: () => {
    captcha.value?.reset()
    if (busy.value?.kind === 'login') busy.value = null
  },
  onSuccess: ({ seq, result }) => {
    if (seq !== stageSeq) return
    if (result.tokens) setTokens(result.tokens)
    else if (result.mfa) {
      stage.value = { kind: 'mfa', challenge: result.mfa }
      factor.method = result.mfa.methods.includes('totp') ? 'totp' : 'recovery'
      factor.code = ''
    }
  },
})

function toggleFactor() {
  if (anyBusy.value) return
  actionError.value = ''
  Object.assign(factor, {
    method: factor.method === 'totp' ? 'recovery' : 'totp',
    code: '',
  })
}

function restart() {
  stageSeq++
  stage.value = { kind: 'credentials' }
  busy.value = null
  actionError.value = ''
  credentials.password = ''
  Object.assign(factor, { method: 'totp', code: '' })
  login.reset()
  verify.reset()
  passkey.reset()
}

const showPassword = computed(() => meta.value?.auth.password_login || route.query.local === '1')
const showRestoreRetry = computed(() => sessionRestoreError.value && hasStoredSession())

async function retryStoredSession() {
  if (anyBusy.value) return
  busy.value = { kind: 'retry_session' }
  actionError.value = ''
  try {
    await refresh()
  } finally {
    if (busy.value?.kind === 'retry_session') busy.value = null
  }
}

const error = computed(() => {
  if (actionError.value) return actionError.value
  const code = route.query.error
  if (typeof code !== 'string') return ''
  return te(`errors.${code}`) ? t(`errors.${code}`) : t('auth.providerFailed', { code })
})

// The accounts signed in in this browser, waiting to be switched back to.
const waiting = computed(() => accounts.value.filter((a) => a.refresh))

const accountLabel = (a: Account) => a.name || a.username || t('auth.accounts.previous')

async function continueAs(a: Account) {
  if (anyBusy.value) return
  actionError.value = ''
  busy.value = { kind: 'resume', accountId: a.id }
  try {
    const outcome = await resumeAccount(a.id)
    if (outcome === 'expired') {
      actionError.value = t('auth.accounts.expired', { account: accountLabel(a) })
      if (a.username && !credentials.username) credentials.username = a.username
    } else if (outcome === 'error') {
      actionError.value = t('errors.network')
    }
  } finally {
    if (busy.value?.kind === 'resume') busy.value = null
  }
}

async function forgetAccount(id: string) {
  if (anyBusy.value) return
  actionError.value = ''
  await removeAccount(id)
}

const providerUrl = (name: string) =>
  `/v1/auth/oidc/${encodeURIComponent(name)}/login?next=${encodeURIComponent(next.value)}`
</script>

<template>
  <AuthShell :title>
    <p
      v-if="meta?.system.announcement"
      class="bg-info/10 text-info mt-5 flex items-start gap-2.5 rounded-lg p-3"
    >
      <Megaphone class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
      <span class="whitespace-pre-line">{{ meta.system.announcement }}</span>
    </p>

    <div
      v-if="showRestoreRetry && !challenge"
      role="alert"
      class="bg-destructive/10 text-destructive mt-5 space-y-2 rounded-lg p-3 text-sm"
    >
      <p class="flex items-start gap-2.5">
        <CircleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
        <span>{{ t('auth.sessionRestoreBody') }}</span>
      </p>
      <Button
        size="sm"
        variant="outline"
        class="w-full"
        :loading="retryingSession"
        @click="retryStoredSession"
      >
        {{ t('common.retry') }}
      </Button>
    </div>

    <section v-if="waiting.length && !challenge" class="mt-5 space-y-2">
      <h2 class="text-muted-foreground text-xs font-medium">{{ t('auth.accounts.continue') }}</h2>
      <div
        v-for="a in waiting"
        :key="a.id"
        class="border-input bg-card flex items-center rounded-md border"
      >
        <button
          type="button"
          class="hover:bg-accent flex min-w-0 flex-1 items-center gap-3 rounded-l-md px-3 py-2 text-left transition-colors disabled:opacity-60"
          :disabled="resumingId !== null"
          @click="continueAs(a)"
        >
          <Avatar :name="a.username || a.name || '?'" :url="a.avatar" />
          <span class="grid min-w-0 flex-1 leading-tight">
            <span class="truncate text-sm font-medium">{{ accountLabel(a) }}</span>
            <span v-if="a.username" class="text-muted-foreground truncate text-xs"
              >@{{ a.username }}</span
            >
          </span>
          <LoaderCircle
            v-if="resumingId === a.id"
            class="text-muted-foreground size-4 shrink-0 animate-spin"
            aria-hidden="true"
          />
        </button>
        <button
          type="button"
          class="text-muted-foreground hover:bg-accent hover:text-foreground flex size-9 shrink-0 items-center justify-center rounded-r-md transition-colors"
          :aria-label="t('auth.accounts.remove', { name: accountLabel(a) })"
          :disabled="resumingId !== null"
          @click="forgetAccount(a.id)"
        >
          <X class="size-4" aria-hidden="true" />
        </button>
      </div>
    </section>

    <p
      v-if="error"
      role="alert"
      class="bg-destructive/10 text-destructive mt-5 flex items-start gap-2.5 rounded-lg p-3"
    >
      <CircleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
      {{ error }}
    </p>

    <div v-if="challenge" class="mt-6 space-y-4">
      <p class="text-muted-foreground">{{ t('auth.secondFactor') }}</p>
      <Button
        v-if="methods.includes('webauthn')"
        class="w-full"
        :disabled="anyBusy"
        :loading="passkey.isPending.value"
        @click="passkey.mutate()"
      >
        <KeyRound />{{ t('auth.usePasskey') }}
      </Button>
      <form
        v-if="methods.includes('totp') || methods.includes('recovery')"
        class="space-y-4"
        @submit.prevent="!anyBusy && verify.mutate()"
      >
        <FormField :label="factor.method === 'totp' ? t('auth.totpCode') : t('auth.recoveryCode')">
          <Input
            v-model="factor.code"
            required
            autofocus
            :inputmode="factor.method === 'totp' ? 'numeric' : 'text'"
            autocomplete="one-time-code"
            :maxlength="factor.method === 'totp' ? 12 : 16"
          />
        </FormField>
        <Button
          type="submit"
          :variant="methods.includes('webauthn') ? 'outline' : 'default'"
          class="w-full"
          :disabled="anyBusy"
          :loading="verify.isPending.value"
        >
          {{ t('auth.verify') }}
        </Button>
      </form>
      <div class="flex justify-between text-xs">
        <button
          v-if="methods.includes('recovery') && methods.includes('totp')"
          type="button"
          class="text-primary font-medium"
          @click="toggleFactor"
        >
          {{ factor.method === 'totp' ? t('auth.useRecovery') : t('auth.useTotp') }}
        </button>
        <button type="button" class="text-muted-foreground ml-auto" @click="restart">
          {{ t('auth.back') }}
        </button>
      </div>
    </div>

    <div v-else-if="metaPending && !showPassword" class="mt-6 space-y-4" role="status">
      <Skeleton class="h-9 w-full" />
      <Skeleton class="h-9 w-full" />
      <Skeleton class="h-9 w-full" />
    </div>

    <div v-else-if="metaError && !meta && !showPassword" class="mt-6 space-y-3" role="alert">
      <p class="text-destructive text-sm">{{ t('auth.loadFailed') }} {{ errorText(metaError) }}</p>
      <Button variant="outline" class="w-full" @click="refetchMeta()">
        {{ t('common.retry') }}
      </Button>
    </div>

    <form v-else-if="showPassword" class="mt-6 space-y-4" @submit.prevent="login.mutate()">
      <FormField :label="t('user.username')">
        <Input v-model="credentials.username" required autofocus autocomplete="username" />
      </FormField>
      <FormField :label="t('user.password')">
        <Input
          v-model="credentials.password"
          type="password"
          required
          autocomplete="current-password"
        />
      </FormField>
      <Captcha
        v-if="challenged && meta"
        ref="captcha"
        v-model="credentials.captcha"
        :provider="meta.auth.captcha.provider"
        :site-key="meta.auth.captcha.site_key"
        action="login"
      />
      <Button
        type="submit"
        class="w-full"
        :loading="login.isPending.value"
        :disabled="challenged && !credentials.captcha"
      >
        {{ t('auth.signIn') }}
      </Button>
      <RouterLink
        v-if="meta?.auth.password_reset"
        to="/forgot-password"
        class="text-muted-foreground hover:text-foreground block text-center text-sm"
      >
        {{ t('auth.forgotPassword') }}
      </RouterLink>
    </form>

    <div v-if="meta?.auth.providers.length && !challenge" class="mt-6 space-y-2">
      <p v-if="showPassword" class="text-muted-foreground flex items-center gap-3 text-xs">
        <span class="bg-border h-px flex-1" />{{ t('auth.or')
        }}<span class="bg-border h-px flex-1" />
      </p>
      <a
        v-for="provider in meta.auth.providers"
        :key="provider.name"
        :href="providerUrl(provider.name)"
        class="border-input bg-card hover:bg-accent flex h-9 items-center justify-center gap-2 rounded-md border text-sm font-medium transition-colors"
      >
        <component
          :is="mark(brandOf(provider.display_name, provider.name)!)"
          v-if="brandOf(provider.display_name, provider.name)"
          class="size-4"
        />
        {{ t('auth.continueWith', { provider: provider.display_name || provider.name }) }}
      </a>
    </div>
  </AuthShell>
</template>
