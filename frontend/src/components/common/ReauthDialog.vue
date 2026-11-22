<script setup lang="ts">
import {
  startAuthentication,
  type PublicKeyCredentialRequestOptionsJSON,
} from '@simplewebauthn/browser'
import { useMutation, useQuery } from '@tanstack/vue-query'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { api, unwrap } from '@/api/client'
import { apiQuery, metaQuery } from '@/api/query'
import FormField from '@/components/common/FormField.vue'
import Segmented from '@/components/common/Segmented.vue'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { reauthRequest } from '@/composables/reauth'
import { errorText } from '@/i18n/errors'

// Asks who the user is again, the ways their account has: its password, a
// code, a passkey, or its identity provider, which signs them in anew and
// sends them back here.
const { t } = useI18n()
const route = useRoute()
const open = computed(() => !!reauthRequest.value)
const { data: options } = useQuery({
  ...apiQuery('/v1/auth/confirm'),
  enabled: open,
  staleTime: 0,
})
const { data: meta } = useQuery(metaQuery)

const method = ref('')
const secret = ref('')
const methods = computed(() => options.value?.methods ?? [])
watch(methods, (offered) => {
  if (!offered.includes(method.value)) method.value = offered[0] ?? ''
})
watch(open, () => (secret.value = ''))
const providerName = (name: string) =>
  meta.value?.auth.providers.find((p) => p.name === name)?.display_name ?? name
const label = (m: string) =>
  m.startsWith('sso:') ? providerName(m.slice(4)) : t(`reauth.methods.${m}`)

function settle(confirmed: boolean) {
  reauthRequest.value?.resolve(confirmed)
  reauthRequest.value = undefined
}

const submit = useMutation({
  mutationFn: async () => {
    const m = method.value
    if (m.startsWith('sso:')) {
      const { url } = await unwrap(
        api.POST('/v1/auth/confirm/sso', { body: { provider: m.slice(4), next: route.fullPath } }),
      )
      window.location.assign(url)
      return false
    }
    if (m === 'webauthn') {
      const started = await unwrap(api.POST('/v1/auth/confirm/webauthn'))
      const credential = await startAuthentication({
        optionsJSON: (started as { publicKey: PublicKeyCredentialRequestOptionsJSON }).publicKey,
      })
      await unwrap(
        api.POST('/v1/auth/confirm', {
          body: { method: m, credential: credential as unknown as Record<string, unknown> },
        }),
      )
      return true
    }
    const body =
      m === 'password'
        ? { method: m as 'password', password: secret.value }
        : { method: m as 'totp' | 'recovery', code: secret.value }
    await unwrap(api.POST('/v1/auth/confirm', { body }))
    return true
  },
  onSuccess: (confirmed) => confirmed && settle(true),
  onError: () => (secret.value = ''),
})
</script>

<template>
  <Dialog :open @update:open="(value) => value || settle(false)">
    <!-- Above the dialog whose action asked for it, which opened first. -->
    <DialogContent class="z-[60]">
      <DialogHeader>
        <DialogTitle>{{ t('reauth.title') }}</DialogTitle>
        <DialogDescription>{{ t('reauth.body') }}</DialogDescription>
      </DialogHeader>
      <form class="space-y-4" @submit.prevent="submit.mutate()">
        <Segmented
          v-if="methods.length > 1"
          v-model="method"
          :label="t('reauth.how')"
          :options="methods.map((value) => ({ value, label: label(value) }))"
        />
        <FormField v-if="method === 'password'" :label="t('reauth.methods.password')">
          <Input v-model="secret" type="password" autocomplete="current-password" required />
        </FormField>
        <FormField v-else-if="method === 'totp' || method === 'recovery'" :label="label(method)">
          <Input v-model="secret" autocomplete="one-time-code" required />
        </FormField>
        <p v-else-if="method.startsWith('sso:')" class="text-muted-foreground">
          {{ t('reauth.sso', { provider: label(method) }) }}
        </p>
        <p v-else-if="!methods.length && options" class="text-muted-foreground">
          {{ t('reauth.none') }}
        </p>
        <p v-if="submit.error.value" class="text-destructive text-sm" role="alert">
          {{ errorText(submit.error.value) }}
        </p>
        <DialogFooter class="pt-2">
          <Button variant="outline" @click="settle(false)">{{ t('common.cancel') }}</Button>
          <Button type="submit" :loading="submit.isPending.value" :disabled="!method">
            {{ t('reauth.confirm') }}
          </Button>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
</template>
