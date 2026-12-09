<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { CircleAlert, Eye, EyeOff, TriangleAlert } from 'lucide-vue-next'
import { computed, onMounted, reactive, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap } from '@/api/client'
import { meQuery } from '@/api/query'
import { Button } from '@/components/ui/button'
import FormField from '@/components/common/FormField.vue'
import IconButton from '@/components/common/IconButton.vue'
import { Input } from '@/components/ui/input'
import OptionSelect from '@/components/common/OptionSelect.vue'
import State from '@/components/common/State.vue'
import { Skeleton } from '@/components/ui/skeleton'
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
import { useModules } from '@/composables/modules'
import { reauthenticated } from '@/composables/reauth'
import { toast } from '@/composables/toast'
import { useQueryParam } from '@/composables/urlState'
import { useTeamDetail } from '@/composables/team'
import { theme, THEMES } from '@/composables/theme'
import { locale, LOCALES } from '@/i18n'
import { errorText } from '@/i18n/errors'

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
const { data: me, error: meError, isPending: mePending, refetch: refetchMe } = useQuery(meQuery)
const impersonating = computed(() => !!me.value?.impersonator)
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
function submitProfile() {
  if (impersonating.value) return
  saveProfile.mutate()
}

const currentPasswordId = useId()
const newPasswordId = useId()
const confirmPasswordId = useId()
const showCurrent = ref(false)
const showNew = ref(false)
const showConfirm = ref(false)

const password = reactive({ current_password: '', new_password: '', confirm_password: '' })
const passwordMismatch = computed(
  () => !!password.confirm_password && password.new_password !== password.confirm_password,
)
const canSubmitPassword = computed(
  () =>
    !impersonating.value &&
    !!password.new_password &&
    password.new_password === password.confirm_password &&
    (!me.value?.has_password || !!password.current_password),
)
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
    done: () => {
      Object.assign(password, { current_password: '', new_password: '', confirm_password: '' })
      showCurrent.value = false
      showNew.value = false
      showConfirm.value = false
    },
  },
)
function submitPassword() {
  if (!canSubmitPassword.value) return
  savePassword.mutate()
}
</script>

<template>
  <State
    v-if="meError && !me"
    :icon="CircleAlert"
    tone="danger"
    :title="t('table.loadFailed')"
    :body="errorText(meError)"
  >
    <Button variant="outline" size="sm" @click="refetchMe()">{{ t('common.retry') }}</Button>
  </State>
  <div v-else-if="mePending && !me" class="max-w-4xl space-y-4" aria-busy="true">
    <Skeleton class="h-9 w-80 rounded-lg" />
    <div class="grid gap-5 lg:grid-cols-2">
      <Skeleton class="h-72 rounded-xl" />
      <Skeleton class="h-72 rounded-xl" />
    </div>
  </div>
  <div v-else-if="me" class="space-y-4">
    <p
      v-if="impersonating"
      class="border-warning/30 bg-warning/10 text-warning flex items-start gap-2.5 rounded-xl border p-3.5 text-sm"
      role="note"
    >
      <TriangleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
      <span>{{ t('profile.impersonationNotice') }}</span>
    </p>
    <TabPanels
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
            @submit.prevent="submitProfile"
          >
            <h2 class="text-base font-semibold">
              {{ t('profile.account', { name: me.username }) }}
            </h2>
            <AvatarField />
            <FormField :label="t('user.displayName')">
              <Input v-model="profile.display_name" autocomplete="name" :disabled="impersonating" />
            </FormField>
            <FormField :label="t('user.email')">
              <Input
                v-model="profile.email"
                type="email"
                autocomplete="email"
                :disabled="impersonating"
              />
            </FormField>
            <footer class="flex justify-end">
              <Button
                type="submit"
                :loading="saveProfile.isPending.value"
                :disabled="impersonating"
              >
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
              @submit.prevent="submitPassword"
            >
              <h2 class="text-base font-semibold">{{ t('user.password') }}</h2>
              <input type="text" :value="me.username" autocomplete="username" hidden />
              <FormField
                v-if="me.has_password"
                :for="currentPasswordId"
                :label="t('profile.currentPassword')"
              >
                <div class="flex items-center gap-1.5">
                  <Input
                    :id="currentPasswordId"
                    v-model="password.current_password"
                    :type="showCurrent ? 'text' : 'password'"
                    required
                    autocomplete="current-password"
                    :disabled="impersonating"
                    class="flex-1"
                  />
                  <IconButton
                    :label="showCurrent ? t('common.hide') : t('common.show')"
                    :disabled="impersonating"
                    @click="showCurrent = !showCurrent"
                  >
                    <EyeOff v-if="showCurrent" /><Eye v-else />
                  </IconButton>
                </div>
              </FormField>
              <FormField
                :for="newPasswordId"
                :label="t('user.newPassword')"
                :hint="t('profile.passwordHint')"
              >
                <div class="flex items-center gap-1.5">
                  <Input
                    :id="newPasswordId"
                    v-model="password.new_password"
                    :type="showNew ? 'text' : 'password'"
                    required
                    minlength="8"
                    autocomplete="new-password"
                    :disabled="impersonating"
                    class="flex-1"
                  />
                  <IconButton
                    :label="showNew ? t('common.hide') : t('common.show')"
                    :disabled="impersonating"
                    @click="showNew = !showNew"
                  >
                    <EyeOff v-if="showNew" /><Eye v-else />
                  </IconButton>
                </div>
              </FormField>
              <FormField
                :for="confirmPasswordId"
                :label="t('profile.confirmPassword')"
                :error="passwordMismatch ? t('profile.passwordMismatch') : undefined"
              >
                <div class="flex items-center gap-1.5">
                  <Input
                    :id="confirmPasswordId"
                    v-model="password.confirm_password"
                    :type="showConfirm ? 'text' : 'password'"
                    required
                    minlength="8"
                    autocomplete="new-password"
                    :disabled="impersonating"
                    class="flex-1"
                  />
                  <IconButton
                    :label="showConfirm ? t('common.hide') : t('common.show')"
                    :disabled="impersonating"
                    @click="showConfirm = !showConfirm"
                  >
                    <EyeOff v-if="showConfirm" /><Eye v-else />
                  </IconButton>
                </div>
              </FormField>
              <footer class="flex justify-end">
                <Button
                  type="submit"
                  :loading="savePassword.isPending.value"
                  :disabled="!canSubmitPassword"
                >
                  {{ t(me.has_password ? 'profile.changePassword' : 'profile.setPassword') }}
                </Button>
              </footer>
            </form>
            <IdentitiesSection />
          </div>
          <fieldset :disabled="impersonating" class="min-w-0">
            <MfaSection />
          </fieldset>
        </div>
      </template>

      <template #sessions>
        <div class="max-w-3xl"><SessionsSection /></div>
      </template>

      <template #developer>
        <fieldset :disabled="impersonating" class="grid max-w-5xl min-w-0 gap-5 lg:grid-cols-2">
          <TokensSection />
          <SshKeysSection />
          <div class="border-border bg-card rounded-xl border p-5 lg:col-span-2">
            <VariablesSection
              :title="t('variables.profileTitle')"
              :hint="t('variables.profileHint')"
            />
          </div>
        </fieldset>
      </template>
    </TabPanels>
  </div>
</template>
