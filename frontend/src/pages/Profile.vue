<script setup lang="ts">
import { computed, onMounted, reactive, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap } from '@/api/client'
import { Button } from '@/components/ui/button'
import FormField from '@/components/common/FormField.vue'
import { Input } from '@/components/ui/input'
import OptionSelect from '@/components/common/OptionSelect.vue'
import AvatarField from '@/components/profile/AvatarField.vue'
import IdentitiesSection from '@/components/profile/IdentitiesSection.vue'
import MfaSection from '@/components/profile/MfaSection.vue'
import SessionsSection from '@/components/profile/SessionsSection.vue'
import SshKeysSection from '@/components/profile/SshKeysSection.vue'
import VariablesSection from '@/components/VariablesSection.vue'
import TokensSection from '@/components/profile/TokensSection.vue'
import TabPanels from '@/components/common/TabPanels.vue'
import UsageMeters from '@/components/UsageMeters.vue'
import { useAction } from '@/composables/action'
import { useMe } from '@/composables/me'
import { useModules } from '@/composables/modules'
import { reauthenticated } from '@/composables/reauth'
import { toast } from '@/composables/toast'
import { useQueryParam } from '@/composables/urlState'
import { useTeamDetail } from '@/composables/team'
import { theme, THEMES } from '@/composables/theme'
import { locale, LOCALES } from '@/i18n'

const { t } = useI18n()
const tab = useQueryParam('tab')
const active = computed({ get: () => tab.value || 'account', set: (value) => (tab.value = value) })
const linked = useQueryParam('linked')
onMounted(() => {
  if (!linked.value) return
  toast.success(t('profile.linked', { provider: linked.value }))
  linked.value = ''
  active.value = 'security'
})
const { me } = useMe()
const { enabled } = useModules()
const moduleTabs = computed(() =>
  enabled.value.flatMap(({ name, profileTabs }) =>
    (profileTabs ?? []).map((tab) => ({ ...tab, label: t(`modules.${name}.tabs.${tab.value}`) })),
  ),
)
const { data: personal } = useTeamDetail(() => me.value?.personal_team_id ?? undefined)

const profile = reactive({ display_name: '', email: '' })
// Taken once the account is known, not whenever it is read again: what is
// being edited stays until it is saved.
watch(
  () => me.value?.id,
  () =>
    Object.assign(profile, { display_name: me.value?.display_name, email: me.value?.email ?? '' }),
  { immediate: true },
)
const saveProfile = useAction(
  () =>
    reauthenticated(() =>
      unwrap(api.PATCH('/v1/users/me', { body: { ...profile, email: profile.email || null } })),
    ),
  { invalidate: ['users'], success: () => t('profile.saved') },
)

const password = reactive({ current_password: '', new_password: '' })
const savePassword = useAction(
  () =>
    reauthenticated(() =>
      unwrap(
        api.PATCH('/v1/users/me', {
          body: {
            new_password: password.new_password,
            current_password: password.current_password || undefined,
          },
        }),
      ),
    ),
  {
    invalidate: ['users'],
    success: () => t('profile.passwordSaved'),
    done: () => Object.assign(password, { current_password: '', new_password: '' }),
  },
)
</script>

<template>
  <TabPanels
    v-if="me"
    v-model="active"
    :label="t('nav.profile')"
    :tabs="[
      { value: 'account', label: t('profile.tabs.account') },
      { value: 'security', label: t('profile.tabs.security') },
      { value: 'sessions', label: t('profile.tabs.sessions') },
      { value: 'developer', label: t('profile.tabs.developer') },
      ...moduleTabs.map(({ value, label }) => ({ value, label })),
    ]"
  >
    <template v-for="part in moduleTabs" :key="part.value" #[part.value]>
      <component :is="part.component" />
    </template>
    <template #account>
      <div class="grid max-w-4xl gap-5 lg:grid-cols-2">
        <form
          class="border-border bg-card space-y-4 rounded-xl border p-5"
          @submit.prevent="saveProfile.mutate()"
        >
          <h2 class="text-base font-semibold">{{ t('profile.account', { name: me.username }) }}</h2>
          <AvatarField />
          <FormField :label="t('user.displayName')">
            <Input v-model="profile.display_name" autocomplete="name" />
          </FormField>
          <FormField :label="t('user.email')">
            <Input v-model="profile.email" type="email" autocomplete="email" />
          </FormField>
          <footer class="flex justify-end">
            <Button type="submit" :loading="saveProfile.isPending.value">
              {{ t('common.save') }}
            </Button>
          </footer>
        </form>
        <div class="space-y-5">
          <section v-if="personal" class="border-border bg-card rounded-xl border p-5">
            <h2 class="mb-4 text-base font-semibold">{{ t('user.personalUsage') }}</h2>
            <UsageMeters :usage="personal.usage" />
          </section>
          <section class="border-border bg-card space-y-4 rounded-xl border p-5">
            <h2 class="text-base font-semibold">{{ t('profile.preferences') }}</h2>
            <FormField :label="t('theme.label')">
              <OptionSelect
                v-model="theme"
                :options="THEMES.map((value) => ({ value, label: t(`theme.${value}`) }))"
              />
            </FormField>
            <FormField :label="t('common.language')">
              <OptionSelect
                v-model="locale"
                :options="Object.entries(LOCALES).map(([value, label]) => ({ value, label }))"
              />
            </FormField>
          </section>
        </div>
      </div>
    </template>

    <template #security>
      <div class="grid max-w-4xl gap-5 lg:grid-cols-2">
        <div class="space-y-5">
          <section
            v-if="me.source !== 'local'"
            class="border-border bg-card space-y-2 rounded-xl border p-5"
          >
            <h2 class="text-base font-semibold">{{ t('user.password') }}</h2>
            <p class="text-muted-foreground text-sm">
              {{ t('profile.externalAccount', { provider: me.source.replace(/^oidc:/, '') }) }}
            </p>
          </section>
          <form
            v-else
            class="border-border bg-card space-y-4 rounded-xl border p-5"
            @submit.prevent="savePassword.mutate()"
          >
            <h2 class="text-base font-semibold">{{ t('user.password') }}</h2>
            <input type="text" :value="me.username" autocomplete="username" hidden />
            <FormField v-if="me.has_password" :label="t('profile.currentPassword')">
              <Input
                v-model="password.current_password"
                type="password"
                required
                autocomplete="current-password"
              />
            </FormField>
            <FormField :label="t('user.newPassword')" :hint="t('profile.passwordHint')">
              <Input
                v-model="password.new_password"
                type="password"
                required
                minlength="8"
                autocomplete="new-password"
              />
            </FormField>
            <footer class="flex justify-end">
              <Button type="submit" :loading="savePassword.isPending.value">
                {{ t(me.has_password ? 'profile.changePassword' : 'profile.setPassword') }}
              </Button>
            </footer>
          </form>
          <IdentitiesSection />
        </div>
        <MfaSection />
      </div>
    </template>

    <template #sessions>
      <div class="max-w-3xl"><SessionsSection /></div>
    </template>

    <template #developer>
      <div class="grid max-w-5xl gap-5 lg:grid-cols-2">
        <TokensSection />
        <SshKeysSection />
        <div class="border-border bg-card rounded-xl border p-5 lg:col-span-2">
          <VariablesSection
            :title="t('variables.profileTitle')"
            :hint="t('variables.profileHint')"
          />
        </div>
      </div>
    </template>
  </TabPanels>
</template>
