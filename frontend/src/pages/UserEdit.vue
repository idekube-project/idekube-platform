<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { api, unwrap } from '@/api/client'
import { rolesQuery, apiQuery } from '@/api/query'
import FormPage from '@/components/FormPage.vue'
import FormSection from '@/components/FormSection.vue'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import FormField from '@/components/common/FormField.vue'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import UsageMeters from '@/components/UsageMeters.vue'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useDraft } from '@/composables/draft'
import { useMe } from '@/composables/me'
import { useTeamDetail } from '@/composables/team'

const { t, te } = useI18n()
const route = useRoute()
const router = useRouter()
const { me } = useMe()
const id = route.params.id as string | undefined
const path = { user_id: id! }

const { data: roles } = useQuery(rolesQuery)
const { data: user, error } = useQuery({
  ...apiQuery('/v1/users/{user_id}', () => ({ params: { path } })),
  enabled: !!id,
})
const personal = computed(() => user.value?.personal_team_id ?? undefined)
const { data: team } = useTeamDetail(() => personal.value)
const isSelf = computed(() => id === me.value?.id)
const roleName = (name: string) => (te(`roles.names.${name}`) ? t(`roles.names.${name}`) : name)

interface Draft {
  username: string
  display_name: string
  email: string
  password: string
  roles: string[]
  active: boolean
}
const { draft, dirty, settle } = useDraft<Draft>(() => {
  const blank = { username: '', display_name: '', email: '', roles: ['user'], status: 'active' }
  const account = id ? user.value : blank
  return (
    account && {
      username: account.username,
      display_name: account.display_name,
      email: account.email ?? '',
      password: '',
      roles: [...account.roles],
      active: account.status !== 'disabled',
    }
  )
})
function toggle(name: string, on: boolean) {
  draft.value!.roles = on
    ? [...draft.value!.roles, name]
    : draft.value!.roles.filter((role) => role !== name)
}

const { data: signIn } = useQuery({
  ...apiQuery('/v1/users/{user_id}/sign-in', () => ({ params: { path } })),
  enabled: !!id,
})
const unblock = useAction(
  () => unwrap(api.DELETE('/v1/users/{user_id}/sign-in/failures', { params: { path } })),
  { invalidate: ['users'], success: () => t('user.unblocked', { name: user.value?.username }) },
)
const resetMfa = useAction(
  () => unwrap(api.DELETE('/v1/users/{user_id}/mfa', { params: { path } })),
  { invalidate: ['users'], success: () => t('user.mfaReset', { name: user.value?.username }) },
)
const signOut = useAction(
  () => unwrap(api.DELETE('/v1/users/{user_id}/sessions', { params: { path } })),
  { invalidate: ['users'], success: () => t('user.signedOut', { name: user.value?.username }) },
)
async function confirmResetMfa() {
  const confirmed = await confirm({
    title: t('user.resetMfaTitle', { name: user.value?.username }),
    body: t('user.resetMfaBody'),
    action: t('user.resetMfa'),
  })
  if (confirmed) resetMfa.mutate()
}

const back = { name: 'users' }
const save = useAction(
  () => {
    const { username, display_name, email, password, roles, active } = draft.value!
    const common = { display_name, email: email || null, password: password || undefined }
    return id
      ? unwrap(
          api.PATCH('/v1/users/{user_id}', {
            params: { path },
            body: {
              ...common,
              ...(!isSelf.value && { roles, status: active ? 'active' : 'disabled' }),
            },
          }),
        )
      : unwrap(api.POST('/v1/users', { body: { ...common, username, roles } }))
  },
  {
    invalidate: ['users'],
    success: () => t(id ? 'user.saved' : 'user.created', { name: draft.value!.username }),
    done: () => {
      settle()
      router.push(back)
    },
  },
)
</script>

<template>
  <FormPage
    :title="id ? t('user.editTitle', { name: user?.username ?? '' }) : t('user.create')"
    :back
    :back-label="t('nav.users')"
    :action="id ? t('common.save') : t('user.create')"
    :ready="!!draft"
    :dirty
    :loading="save.isPending.value"
    :error
    @submit="save.mutate()"
  >
    <template v-if="draft">
      <FormSection :title="t('user.account')">
        <FormField v-if="!id" :label="t('user.username')">
          <Input v-model="draft.username" required maxlength="64" autocomplete="off" />
        </FormField>
        <div class="grid gap-4 sm:grid-cols-2">
          <FormField :label="t('user.displayName')">
            <Input v-model="draft.display_name" autocomplete="off" />
          </FormField>
          <FormField :label="t('user.email')">
            <Input v-model="draft.email" type="email" autocomplete="off" />
          </FormField>
        </div>
      </FormSection>

      <FormSection :title="t('user.access')">
        <FormField
          :label="id ? t('user.newPassword') : t('user.password')"
          :hint="id ? t('user.passwordKeep') : t('user.passwordOptional')"
        >
          <Input
            v-model="draft.password"
            type="password"
            minlength="8"
            autocomplete="new-password"
          />
        </FormField>
        <template v-if="!isSelf">
          <fieldset>
            <legend class="mb-1.5 text-[13px] font-medium">{{ t('user.roles') }}</legend>
            <label
              v-for="role in roles ?? []"
              :key="role.name"
              class="flex items-start gap-2.5 py-1"
            >
              <Checkbox
                class="mt-0.5"
                :model-value="draft.roles.includes(role.name)"
                @update:model-value="(on) => toggle(role.name, on === true)"
              />
              <span>
                <span class="font-medium">{{ roleName(role.name) }}</span>
                <span
                  v-if="te(`roles.hints.${role.name}`) || role.description"
                  class="text-muted-foreground block text-xs"
                >
                  {{ role.description || t(`roles.hints.${role.name}`) }}
                </span>
              </span>
            </label>
          </fieldset>
          <label v-if="id" class="flex items-center justify-between gap-4">
            <span class="text-[13px] font-medium">{{ t('user.active') }}</span>
            <Switch v-model="draft.active" />
          </label>
        </template>
      </FormSection>
    </template>

    <template #aside>
      <div v-if="id && !isSelf" class="flex flex-col gap-2">
        <h3 class="text-muted-foreground text-xs">{{ t('user.security') }}</h3>
        <template v-if="signIn?.blocked">
          <p class="bg-warning/10 text-warning rounded-lg p-3 text-xs">{{ t('user.blocked') }}</p>
          <Button size="sm" :loading="unblock.isPending.value" @click="unblock.mutate()">
            {{ t('user.unblock') }}
          </Button>
        </template>
        <Button
          variant="outline"
          size="sm"
          :loading="signOut.isPending.value"
          @click="signOut.mutate()"
        >
          {{ t('user.signOutEverywhere') }}
        </Button>
        <Button variant="outline" size="sm" @click="confirmResetMfa">{{
          t('user.resetMfa')
        }}</Button>
      </div>
      <div v-if="team">
        <h3 class="text-muted-foreground mb-3 text-xs">{{ t('user.personalUsage') }}</h3>
        <UsageMeters :usage="team.usage" />
        <RouterLink
          :to="{ name: 'team', params: { id: team.id }, query: { tab: 'settings' } }"
          class="text-primary mt-3 inline-block text-xs font-medium"
        >
          {{ t('user.manageQuota') }}
        </RouterLink>
      </div>
    </template>
  </FormPage>
</template>
