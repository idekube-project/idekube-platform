<script setup lang="ts">
import { reactive } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { api, unwrap } from '@/api/client'
import AuthShell from '@/components/AuthShell.vue'
import FormField from '@/components/common/FormField.vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { useAction } from '@/composables/action'

// Setting a new password with the link sent by email; its token is in the
// fragment, which no server is sent.
const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const form = reactive({ password: '' })
const reset = useAction(
  () =>
    unwrap(
      api.POST('/v1/auth/password/reset', {
        body: { token: route.hash.slice(1), password: form.password },
      }),
    ),
  { invalidate: [], success: () => t('auth.reset.done'), done: () => router.replace('/login') },
)
</script>

<template>
  <AuthShell :title="t('auth.reset.title')">
    <form class="mt-6 space-y-4" @submit.prevent="reset.mutate()">
      <FormField :label="t('user.newPassword')" :hint="t('profile.passwordHint')">
        <Input
          v-model="form.password"
          type="password"
          required
          minlength="8"
          autofocus
          autocomplete="new-password"
        />
      </FormField>
      <Button type="submit" class="w-full" :loading="reset.isPending.value">
        {{ t('auth.reset.save') }}
      </Button>
    </form>
  </AuthShell>
</template>
