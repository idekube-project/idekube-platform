<script setup lang="ts">
import { useQuery, useQueryClient } from '@tanstack/vue-query'
import { TriangleAlert, WifiOff } from 'lucide-vue-next'
import { ConfigProvider } from 'reka-ui'
import { computed, onErrorCaptured, onScopeDispose, ref, watch, watchEffect } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import {
  clearTokens,
  hasStoredSession,
  onSessionReset,
  refresh,
  remember,
  sessionRestoreError,
  signedIn,
  signOutReason,
} from './api/auth'
import { api } from './api/client'
import { meQuery, metaQuery, queriesOf } from './api/query'
import ConfirmDialog from './components/common/ConfirmDialog.vue'
import ReauthDialog from './components/common/ReauthDialog.vue'
import State from './components/common/State.vue'
import { Button } from './components/ui/button'
import { Toaster } from './components/ui/sonner'
import { TooltipProvider } from './components/ui/tooltip'
import { useModules } from './composables/modules'
import { dark, paint, theme } from './composables/theme'
import { toast } from './composables/toast'
import { locale } from './i18n'
import { checkRouteAccess } from './router'

const { t, te } = useI18n()
const route = useRoute()
const router = useRouter()
const queryClient = useQueryClient()
const { data: meta } = useQuery(metaQuery)

watchEffect(() => {
  if (meta.value) document.title = meta.value.system.site_name
})

// Until the platform says how, the pages keep what public/theme.js painted.
const { enabled, told } = useModules()
watchEffect(() => {
  if (!meta.value) return
  const by = enabled.value.map((m) => m.paint?.(told(m.name) as never)).find(Boolean)
  paint(by, dark.value)
})

// What reaches people outside of the platform, e.g. an email, is written in
// the language their browser last read it in.
const { data: me } = useQuery({ ...meQuery, enabled: signedIn })
watch(
  [() => me.value?.locale, locale, signedIn],
  async ([remembered, reading, isSignedIn], _prev, onCleanup) => {
    if (
      !isSignedIn ||
      remembered === undefined ||
      remembered === reading ||
      me.value?.impersonator
    ) {
      return
    }
    const controller = new AbortController()
    onCleanup(() => controller.abort())
    try {
      const { data } = await api.PATCH('/v1/users/me', {
        body: { locale: reading },
        signal: controller.signal,
      })
      if (data && !controller.signal.aborted && signedIn.value) {
        queryClient.setQueryData(meQuery.queryKey, data)
      }
    } catch {
      // Best-effort preference sync; aborts on navigation/sign-out and retries on next load.
    }
  },
)

// The browser keeps the accounts it is signed in as, to switch among them.
watch(me, (value) => value && signedIn.value && remember(value))

// Cancel in-flight requests before clearing cache on every identity transition
// so responses from the previous account cannot repopulate the cache.
onScopeDispose(
  onSessionReset(() => {
    const metaQueries = queriesOf('meta')
    const predicate = (query: { queryKey: readonly unknown[] }) => !metaQueries.predicate(query)
    void queryClient.cancelQueries({ predicate })
    queryClient.removeQueries({ predicate })
  }),
)

watch(signedIn, (value) => {
  if (value) {
    if (!route.meta.public) {
      void checkRouteAccess(route)
        .then((redirect) => redirect && router.replace(redirect))
        .catch(() => undefined)
    }
    return
  }
  if (!route.meta.public && !(sessionRestoreError.value && hasStoredSession())) {
    const keepNext = signOutReason.value === 'expired' && route.fullPath !== '/'
    void router.replace(
      keepNext ? { name: 'login', query: { next: route.fullPath } } : { name: 'login' },
    )
  }
})

// Surface errors redirected back to authenticated pages (e.g. OIDC link or SSO re-auth)
// and remove the query parameter so reloading does not replay the message.
watch(
  () => [route.meta.public, route.query.error] as const,
  ([isPublic, code]) => {
    if (isPublic || typeof code !== 'string' || !code) return
    toast.error(te(`errors.${code}`) ? t(`errors.${code}`) : t('auth.providerFailed', { code }))
    const query = { ...route.query }
    delete query.error
    void router.replace({ path: route.path, query, hash: route.hash })
  },
  { immediate: true },
)

const restoreBlocked = computed(
  () => !route.meta.public && !signedIn.value && sessionRestoreError.value && hasStoredSession(),
)
const retryingRestore = ref(false)

async function retryRestore() {
  retryingRestore.value = true
  try {
    const ok = await refresh()
    if (!ok && !hasStoredSession()) {
      await router.replace({ name: 'login', query: { next: route.fullPath } })
    }
  } finally {
    retryingRestore.value = false
  }
}

function clearAndSignIn() {
  clearTokens()
  void router.replace({ name: 'login', query: { next: route.fullPath } })
}

const renderError = ref<unknown>()

onErrorCaptured((err) => {
  renderError.value = err
  console.error(err)
  return false
})

watch(
  () => route.fullPath,
  () => {
    renderError.value = undefined
  },
)

function reloadPage() {
  window.location.reload()
}

async function goHome() {
  if (route.path !== '/') {
    await router.push('/')
  }
  renderError.value = undefined
}
</script>

<template>
  <ConfigProvider>
    <TooltipProvider :delay-duration="300">
      <div v-if="renderError" class="flex min-h-dvh items-center justify-center p-6">
        <State
          :icon="TriangleAlert"
          tone="danger"
          :title="t('errorBoundary.title')"
          :body="t('errorBoundary.body')"
        >
          <div class="flex flex-wrap justify-center gap-2">
            <Button @click="reloadPage">
              {{ t('errorBoundary.reload') }}
            </Button>
            <Button variant="outline" @click="goHome">
              {{ t('errorBoundary.goHome') }}
            </Button>
          </div>
        </State>
      </div>
      <div v-else-if="restoreBlocked" class="flex min-h-dvh items-center justify-center p-6">
        <State
          :icon="WifiOff"
          tone="danger"
          :title="t('auth.sessionRestoreTitle')"
          :body="t('auth.sessionRestoreBody')"
        >
          <div class="flex flex-wrap justify-center gap-2">
            <Button :loading="retryingRestore" @click="retryRestore">
              {{ t('common.retry') }}
            </Button>
            <Button variant="outline" @click="clearAndSignIn">
              {{ t('auth.signOut') }}
            </Button>
          </div>
        </State>
      </div>
      <RouterView v-else />
      <ConfirmDialog />
      <ReauthDialog />
      <Toaster
        :theme="theme"
        close-button
        :close-button-aria-label="t('common.close')"
        :container-aria-label="t('common.notification')"
      />
    </TooltipProvider>
  </ConfigProvider>
</template>
