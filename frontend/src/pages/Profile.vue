<script setup lang="ts">
import { reactive, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap } from '@/api/client'
import Button from '@/components/ui/Button.vue'
import Field from '@/components/ui/Field.vue'
import Input from '@/components/ui/Input.vue'
import Select from '@/components/ui/Select.vue'
import UsageMeters from '@/components/UsageMeters.vue'
import { useAction } from '@/composables/action'
import { useMe } from '@/composables/me'
import { useTeamDetail } from '@/composables/team'
import { theme, THEMES } from '@/composables/theme'
import { locale, LOCALES } from '@/i18n'

const { t } = useI18n()
const { me } = useMe()
const { data: personal } = useTeamDetail(() => me.value?.personal_team_id ?? undefined)

const profile = reactive({ display_name: '', email: '' })
watch(
  me,
  (value) =>
    Object.assign(profile, { display_name: value?.display_name, email: value?.email ?? '' }),
  { immediate: true },
)
const saveProfile = useAction(
  () => unwrap(api.PATCH('/v1/users/me', { body: { ...profile, email: profile.email || null } })),
  { invalidate: ['me'], success: () => t('profile.saved') },
)

const password = reactive({ current_password: '', new_password: '' })
const savePassword = useAction(
  () =>
    unwrap(
      api.PATCH('/v1/users/me', {
        body: {
          new_password: password.new_password,
          current_password: password.current_password || undefined,
        },
      }),
    ),
  {
    invalidate: ['me'],
    success: () => t('profile.passwordSaved'),
    done: () => Object.assign(password, { current_password: '', new_password: '' }),
  },
)
</script>

<template>
  <div v-if="me" class="grid max-w-4xl gap-5 lg:grid-cols-2">
    <section v-if="personal" class="border-line bg-surface rounded-xl border p-5 lg:col-span-2">
      <h2 class="mb-4 text-base font-semibold">{{ t('user.personalUsage') }}</h2>
      <UsageMeters :usage="personal.usage" />
    </section>

    <form
      class="border-line bg-surface space-y-4 rounded-xl border p-5"
      @submit.prevent="saveProfile.mutate()"
    >
      <h2 class="text-base font-semibold">{{ t('profile.account', { name: me.username }) }}</h2>
      <Field :label="t('user.displayName')">
        <Input v-model="profile.display_name" autocomplete="name" />
      </Field>
      <Field :label="t('user.email')">
        <Input v-model="profile.email" type="email" autocomplete="email" />
      </Field>
      <footer class="flex justify-end">
        <Button type="submit" variant="primary" :loading="saveProfile.isPending.value">
          {{ t('common.save') }}
        </Button>
      </footer>
    </form>

    <form
      class="border-line bg-surface space-y-4 rounded-xl border p-5"
      @submit.prevent="savePassword.mutate()"
    >
      <h2 class="text-base font-semibold">{{ t('user.password') }}</h2>
      <input type="text" :value="me.username" autocomplete="username" hidden />
      <Field v-if="me.has_password" :label="t('profile.currentPassword')">
        <Input
          v-model="password.current_password"
          type="password"
          required
          autocomplete="current-password"
        />
      </Field>
      <Field :label="t('user.newPassword')">
        <Input
          v-model="password.new_password"
          type="password"
          required
          minlength="8"
          autocomplete="new-password"
        />
      </Field>
      <footer class="flex justify-end">
        <Button type="submit" variant="primary" :loading="savePassword.isPending.value">
          {{ t(me.has_password ? 'profile.changePassword' : 'profile.setPassword') }}
        </Button>
      </footer>
    </form>

    <section class="border-line bg-surface space-y-4 rounded-xl border p-5 lg:col-span-2">
      <h2 class="text-base font-semibold">{{ t('profile.preferences') }}</h2>
      <div class="grid gap-4 sm:grid-cols-2">
        <Field :label="t('theme.label')">
          <Select
            v-model="theme"
            :options="THEMES.map((value) => ({ value, label: t(`theme.${value}`) }))"
          />
        </Field>
        <Field :label="t('common.language')">
          <Select
            v-model="locale"
            :options="Object.entries(LOCALES).map(([value, label]) => ({ value, label }))"
          />
        </Field>
      </div>
    </section>
  </div>
</template>
