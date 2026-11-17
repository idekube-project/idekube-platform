<script setup lang="ts">
import { useMutation, useQuery } from '@tanstack/vue-query'
import { CircleAlert, Megaphone, SquareTerminal } from 'lucide-vue-next'
import { computed, reactive, watchEffect } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { setTokens, signedIn } from '@/api/auth'
import { api, unwrap } from '@/api/client'
import { metaQuery } from '@/api/query'
import PreferenceMenus from '@/components/PreferenceMenus.vue'
import Button from '@/components/ui/Button.vue'
import Field from '@/components/ui/Field.vue'
import Input from '@/components/ui/Input.vue'
import { errorText } from '@/i18n/errors'
import { safeNext } from '@/router'

const { t, te } = useI18n()
const route = useRoute()
const router = useRouter()
const { data: meta } = useQuery(metaQuery)

const next = computed(() => safeNext(route.query.next))
watchEffect(() => signedIn.value && router.replace(next.value))

const credentials = reactive({ username: '', password: '' })
const login = useMutation({
  mutationFn: () => unwrap(api.POST('/v1/auth/login', { body: credentials })),
  onSuccess: setTokens,
})

const showPassword = computed(() => meta.value?.password_login || route.query.local === '1')
const error = computed(() => {
  if (login.error.value) return errorText(login.error.value)
  const code = route.query.error
  if (typeof code !== 'string') return ''
  return te(`errors.${code}`) ? t(`errors.${code}`) : t('auth.providerFailed', { code })
})

const providerUrl = (name: string) =>
  `/v1/auth/oidc/${encodeURIComponent(name)}/login?next=${encodeURIComponent(next.value)}`
</script>

<template>
  <div class="flex min-h-dvh flex-col">
    <header class="flex justify-end p-3"><PreferenceMenus /></header>
    <main class="mx-auto flex w-full max-w-sm flex-1 flex-col justify-center px-4 pb-24">
      <span class="bg-brand text-brand-fg mb-5 flex size-10 items-center justify-center rounded-xl">
        <SquareTerminal class="size-5" aria-hidden="true" />
      </span>
      <h1 class="text-xl font-semibold">{{ t('auth.title', { site: meta?.site_name }) }}</h1>

      <p
        v-if="meta?.announcement"
        class="bg-info-soft text-info-text mt-5 flex items-start gap-2.5 rounded-lg p-3"
      >
        <Megaphone class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
        <span class="whitespace-pre-line">{{ meta.announcement }}</span>
      </p>
      <p
        v-if="error"
        role="alert"
        class="bg-danger-soft text-danger-text mt-5 flex items-start gap-2.5 rounded-lg p-3"
      >
        <CircleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
        {{ error }}
      </p>

      <form v-if="showPassword" class="mt-6 space-y-4" @submit.prevent="login.mutate()">
        <Field :label="t('user.username')">
          <Input v-model="credentials.username" required autofocus autocomplete="username" />
        </Field>
        <Field :label="t('user.password')">
          <Input
            v-model="credentials.password"
            type="password"
            required
            autocomplete="current-password"
          />
        </Field>
        <Button type="submit" variant="primary" class="w-full" :loading="login.isPending.value">
          {{ t('auth.signIn') }}
        </Button>
      </form>

      <div v-if="meta?.providers.length" class="mt-6 space-y-2">
        <p v-if="showPassword" class="text-muted flex items-center gap-3 text-xs">
          <span class="bg-line h-px flex-1" />{{ t('auth.or') }}<span class="bg-line h-px flex-1" />
        </p>
        <a
          v-for="provider in meta.providers"
          :key="provider.name"
          :href="providerUrl(provider.name)"
          class="border-line-strong bg-surface hover:bg-raised flex h-9 items-center justify-center rounded-md border"
        >
          {{ t('auth.continueWith', { provider: provider.display_name || provider.name }) }}
        </a>
      </div>
    </main>
  </div>
</template>
