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
const captchaFailed = ref(false)
const challenge = ref<Schemas['MFAChallenge']>()
const accountError = ref('')
const resumingId = ref<string | null>(null)
const retryingSession = ref(false)

const factor = reactive({ method: 'totp' as 'totp' | 'recovery', code: '' })
const methods = computed(() => challenge.value?.methods ?? [])

const verify = useMutation({
  onMutate: () => {
    login.reset()
    passkey.reset()
  },
  mutationFn: () =>
    unwrap(
      api.POST('/v1/auth/mfa/verify', {
        body: { ticket: challenge.value!.ticket, method: factor.method, code: factor.code },
      }),
    ),
  onSuccess: setTokens,
  onError: () => (factor.code = ''),
})

const passkey = useMutation({
  onMutate: () => {
    login.reset()
    verify.reset()
  },
  mutationFn: async () => {
    const ticket = challenge.value!.ticket
    const options = await unwrap(api.POST('/v1/auth/mfa/webauthn/options', { body: { ticket } }))
    const credential = await startAuthentication({
      optionsJSON: (options as { publicKey: PublicKeyCredentialRequestOptionsJSON }).publicKey,
    })
    return unwrap(
      api.POST('/v1/auth/mfa/webauthn/verify', {
        body: { ticket, credential: credential as unknown as Record<string, unknown> },
      }),
    )
  },
  onSuccess: setTokens,
})

const login = useMutation({
  onMutate: () => {
    accountError.value = ''
    verify.reset()
    passkey.reset()
  },
  mutationFn: () => unwrap(api.POST('/v1/auth/login', { body: credentials })),
  onError: (failure) => {
    if (failure instanceof ApiError && failure.code.startsWith('captcha_')) asked.value = true
  },
  // A token is good for one attempt.
  onSettled: () => captcha.value?.reset(),
  onSuccess: (result) => {
    if (result.tokens) setTokens(result.tokens)
    else {
      challenge.value = result.mfa ?? undefined
      factor.method = methods.value.includes('totp') ? 'totp' : 'recovery'
    }
  },
})

function toggleFactor() {
  verify.reset()
  passkey.reset()
  Object.assign(factor, {
    method: factor.method === 'totp' ? 'recovery' : 'totp',
    code: '',
  })
}

function restart() {
  challenge.value = undefined
  credentials.password = ''
  Object.assign(factor, { method: 'totp', code: '' })
  login.reset()
  verify.reset()
  passkey.reset()
}

const showPassword = computed(() => meta.value?.auth.password_login || route.query.local === '1')
const showRestoreRetry = computed(() => sessionRestoreError.value && hasStoredSession())

async function retryStoredSession() {
  retryingSession.value = true
  accountError.value = ''
  try {
    await refresh()
  } finally {
    retryingSession.value = false
  }
}

const error = computed(() => {
  const failure = login.error.value ?? verify.error.value ?? passkey.error.value
  if (failure) return isPasskeyCancelled(failure) ? t('auth.passkeyCancelled') : errorText(failure)
  if (accountError.value) return accountError.value
  const code = route.query.error
  if (typeof code !== 'string') return ''
  return te(`errors.${code}`) ? t(`errors.${code}`) : t('auth.providerFailed', { code })
})

// The accounts signed in in this browser, waiting to be switched back to.
const waiting = computed(() => accounts.value.filter((a) => a.refresh))

const accountLabel = (a: Account) => a.name || a.username || t('auth.accounts.previous')

async function continueAs(a: Account) {
  if (resumingId.value) return
  accountError.value = ''
  resumingId.value = a.id
  try {
    const outcome = await resumeAccount(a.id)
    if (outcome === 'expired') {
      accountError.value = t('auth.accounts.expired', { account: accountLabel(a) })
      if (a.username && !credentials.username) credentials.username = a.username
    } else if (outcome === 'error') {
      accountError.value = t('errors.network')
    }
  } finally {
    resumingId.value = null
  }
}

async function forgetAccount(id: string) {
  accountError.value = ''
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
        :loading="passkey.isPending.value"
        @click="passkey.mutate()"
      >
        <KeyRound />{{ t('auth.usePasskey') }}
      </Button>
      <form
        v-if="methods.includes('totp') || methods.includes('recovery')"
        class="space-y-4"
        @submit.prevent="verify.mutate()"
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
      <template v-if="challenged && meta">
        <Captcha
          ref="captcha"
          v-model="credentials.captcha"
          :provider="meta.auth.captcha.provider"
          :site-key="meta.auth.captcha.site_key"
          action="login"
          @failed="captchaFailed = true"
        />
        <p v-if="captchaFailed" class="text-destructive text-xs">
          {{ t('auth.challengeFailed') }}
        </p>
      </template>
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
