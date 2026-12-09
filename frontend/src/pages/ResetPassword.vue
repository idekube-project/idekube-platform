<script setup lang="ts">
import { CircleAlert, Eye, EyeOff } from 'lucide-vue-next'
import { computed, onMounted, reactive, ref, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { ApiError, api, unwrap } from '@/api/client'
import AuthShell from '@/components/AuthShell.vue'
import FormField from '@/components/common/FormField.vue'
import IconButton from '@/components/common/IconButton.vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { useAction } from '@/composables/action'

// Setting a new password with the link sent by email; its token is in the
// fragment, which no server is sent.
const { t } = useI18n()
const route = useRoute()
const router = useRouter()

function readHashToken(): string {
  const raw = (typeof window !== 'undefined' ? window.location.hash : route.hash).slice(1)
  if (!raw) return ''
  try {
    return decodeURIComponent(raw)
  } catch {
    return raw
  }
}

const token = ref(readHashToken())
const expired = ref(false)

onMounted(() => {
  if (token.value && window.location.hash) {
    history.replaceState(history.state, '', window.location.pathname + window.location.search)
  }
})

const passwordId = useId()
const confirmId = useId()
const showPassword = ref(false)
const showConfirm = ref(false)
const form = reactive({ password: '', confirm: '' })

const mismatch = computed(() => !!form.confirm && form.password !== form.confirm)
const canSubmit = computed(() => !!token.value && !!form.password && form.password === form.confirm)

const reset = useAction(
  () =>
    unwrap(
      api.POST('/v1/auth/password/reset', {
        body: { token: token.value, password: form.password },
      }),
    ),
  {
    invalidate: [],
    success: () => t('auth.reset.done'),
    done: () => void router.replace('/login'),
    onError: (err) => {
      if (err instanceof ApiError && err.code === 'reset_link_invalid') {
        expired.value = true
      }
    },
  },
)

function submit() {
  if (!canSubmit.value) return
  reset.mutate()
}
</script>

<template>
  <AuthShell :title="t('auth.reset.title')">
    <div v-if="!token || expired" class="mt-5 space-y-4">
      <div
        class="bg-destructive/10 text-destructive flex items-start gap-2.5 rounded-lg p-3 text-sm"
        role="alert"
      >
        <CircleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
        <div class="space-y-1">
          <p class="font-medium">
            {{ t(expired ? 'auth.reset.expiredTitle' : 'auth.reset.missingTitle') }}
          </p>
          <p>{{ t(expired ? 'auth.reset.expiredBody' : 'auth.reset.missingBody') }}</p>
        </div>
      </div>
      <Button as-child class="w-full">
        <RouterLink to="/forgot-password">{{ t('auth.reset.requestNew') }}</RouterLink>
      </Button>
    </div>

    <form v-else class="mt-6 space-y-4" @submit.prevent="submit">
      <FormField :for="passwordId" :label="t('user.newPassword')" :hint="t('profile.passwordHint')">
        <div class="flex items-center gap-1.5">
          <Input
            :id="passwordId"
            v-model="form.password"
            :type="showPassword ? 'text' : 'password'"
            required
            minlength="8"
            autofocus
            autocomplete="new-password"
            class="flex-1"
          />
          <IconButton
            :label="showPassword ? t('common.hide') : t('common.show')"
            @click="showPassword = !showPassword"
          >
            <EyeOff v-if="showPassword" /><Eye v-else />
          </IconButton>
        </div>
      </FormField>
      <FormField
        :for="confirmId"
        :label="t('profile.confirmPassword')"
        :error="mismatch ? t('profile.passwordMismatch') : undefined"
      >
        <div class="flex items-center gap-1.5">
          <Input
            :id="confirmId"
            v-model="form.confirm"
            :type="showConfirm ? 'text' : 'password'"
            required
            minlength="8"
            autocomplete="new-password"
            class="flex-1"
          />
          <IconButton
            :label="showConfirm ? t('common.hide') : t('common.show')"
            @click="showConfirm = !showConfirm"
          >
            <EyeOff v-if="showConfirm" /><Eye v-else />
          </IconButton>
        </div>
      </FormField>
      <Button type="submit" class="w-full" :loading="reset.isPending.value" :disabled="!canSubmit">
        {{ t('auth.reset.save') }}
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
