<script setup lang="ts">
import { useMutation, useQuery } from '@tanstack/vue-query'
import { MailCheck } from 'lucide-vue-next'
import { computed, reactive, ref, useTemplateRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap } from '@/api/client'
import { metaQuery } from '@/api/query'
import AuthShell from '@/components/AuthShell.vue'
import Captcha from '@/components/Captcha.vue'
import FormField from '@/components/common/FormField.vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { toast } from '@/composables/toast'
import { errorText } from '@/i18n/errors'

// Asking for a link to set a new password: the answer is the same whether
// an account matched or not.
const { t } = useI18n()
const { data: meta } = useQuery(metaQuery)
const form = reactive({ login: '', captcha: '' })
const sent = ref(false)
const captcha = useTemplateRef<InstanceType<typeof Captcha>>('captcha')
const captchaFailed = ref(false)
const challenged = computed(
  () => meta.value?.auth.captcha.provider !== 'off' && meta.value?.auth.captcha.mode === 'always',
)
const ask = useMutation({
  mutationFn: () => unwrap(api.POST('/v1/auth/password/forgot', { body: form })),
  onSuccess: () => (sent.value = true),
  onError: (error) => {
    toast.error(errorText(error))
  },
  onSettled: () => captcha.value?.reset(),
})
</script>

<template>
  <AuthShell :title="t('auth.reset.forgotTitle')">
    <p v-if="sent" class="bg-muted mt-5 flex items-start gap-2.5 rounded-lg p-3" role="status">
      <MailCheck class="mt-0.5 size-4 shrink-0" aria-hidden="true" />{{ t('auth.reset.sent') }}
    </p>
    <form v-else class="mt-6 space-y-4" @submit.prevent="ask.mutate()">
      <p class="text-muted-foreground text-sm">{{ t('auth.reset.forgotHint') }}</p>
      <FormField :label="t('auth.reset.login')">
        <Input v-model="form.login" required autofocus autocomplete="username" />
      </FormField>
      <template v-if="challenged && meta">
        <Captcha
          ref="captcha"
          v-model="form.captcha"
          :provider="meta.auth.captcha.provider"
          :site-key="meta.auth.captcha.site_key"
          action="forgot"
          @failed="captchaFailed = true"
        />
        <p v-if="captchaFailed" class="text-destructive text-xs">
          {{ t('auth.challengeFailed') }}
        </p>
      </template>
      <Button
        type="submit"
        class="w-full"
        :loading="ask.isPending.value"
        :disabled="challenged && !form.captcha"
      >
        {{ t('auth.reset.send') }}
      </Button>
    </form>
    <RouterLink
      to="/login"
      class="text-muted-foreground hover:text-foreground mt-4 block text-center text-sm"
    >
      {{ t('auth.reset.backToSignIn') }}
    </RouterLink>
  </AuthShell>
</template>
