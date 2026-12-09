<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { Check, Copy, Eye, EyeOff } from 'lucide-vue-next'
import { computed, onBeforeUnmount, ref, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { api, unwrap } from '@/api/client'
import { rolesQuery, apiQuery } from '@/api/query'
import FormPage from '@/components/FormPage.vue'
import FormSection from '@/components/FormSection.vue'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import FormField from '@/components/common/FormField.vue'
import IconButton from '@/components/common/IconButton.vue'
import TagsEditor from '@/components/common/TagsEditor.vue'
import { Textarea } from '@/components/ui/textarea'
import { Input } from '@/components/ui/input'
import CheckedInput from '@/components/common/CheckedInput.vue'
import { copyText } from '@/lib/clipboard'
import { rules } from '@/lib/rules'
import { Switch } from '@/components/ui/switch'
import UsageMeters from '@/components/UsageMeters.vue'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useDraft } from '@/composables/draft'
import { useMe } from '@/composables/me'
import { useTeamDetail } from '@/composables/team'
import { toast } from '@/composables/toast'

const { t, te } = useI18n()
const route = useRoute()
const router = useRouter()
const { me, can } = useMe()
const id = route.params.id as string | undefined
const path = { user_id: id! }

const canReadRoles = computed(() => can('role:read'))
const { data: roles } = useQuery({ ...rolesQuery, enabled: canReadRoles })
const {
  data: user,
  error,
  refetch,
} = useQuery({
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
  tags: string[]
  note: string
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
      tags: [...(('tags' in account && account.tags) || [])],
      note: ('note' in account && account.note) || '',
    }
  )
})
function toggle(name: string, on: boolean) {
  draft.value!.roles = on
    ? [...draft.value!.roles, name]
    : draft.value!.roles.filter((role) => role !== name)
}

const { data: knownTags } = useQuery({
  ...apiQuery('/v1/users/tags'),
  enabled: !!id,
  select: (tags) => tags.map(({ tag }) => tag),
})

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
async function confirmSignOut() {
  const confirmed = await confirm({
    title: t('user.signOutTitle', { name: user.value?.username }),
    body: t('user.signOutBody'),
    action: t('user.signOutEverywhere'),
  })
  if (confirmed) signOut.mutate()
}

const passwordId = useId()
const passwordShown = ref(false)
const passwordCopied = ref(false)
let copyTimer: ReturnType<typeof setTimeout> | undefined

async function copyPassword() {
  const value = draft.value?.password
  if (!value) return
  const ok = await copyText(value)
  if (copyTimer) clearTimeout(copyTimer)
  if (ok) {
    passwordCopied.value = true
    copyTimer = setTimeout(() => {
      passwordCopied.value = false
    }, 2000)
  } else {
    passwordCopied.value = false
    toast.error(t('common.copyFailed'))
  }
}

onBeforeUnmount(() => {
  if (copyTimer) clearTimeout(copyTimer)
})

const back = { name: 'users' }
const save = useAction(
  () => {
    const { username, display_name, email, password, roles, active, tags, note } = draft.value!
    const common = { display_name, email: email || null, password: password || undefined }
    return id
      ? unwrap(
          api.PATCH('/v1/users/{user_id}', {
            params: { path },
            body: {
              ...common,
              tags,
              note,
              ...(!isSelf.value && {
                ...(canReadRoles.value && { roles }),
                status: active ? 'active' : 'disabled',
              }),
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
    :retry="() => void refetch()"
    @submit="save.mutate()"
  >
    <template v-if="draft">
      <FormSection :title="t('user.account')">
        <FormField v-if="!id" :label="t('user.username')">
          <CheckedInput
            v-model="draft.username"
            required
            :rule="rules.username"
            autocomplete="off"
          />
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
          :for="passwordId"
          :label="id ? t('user.newPassword') : t('user.password')"
          :hint="id ? t('user.passwordKeep') : t('user.passwordOptional')"
        >
          <div class="flex items-center gap-1.5">
            <Input
              :id="passwordId"
              v-model="draft.password"
              :type="passwordShown ? 'text' : 'password'"
              minlength="8"
              autocomplete="new-password"
              class="flex-1"
            />
            <IconButton
              :label="passwordShown ? t('common.hide') : t('common.show')"
              @click="passwordShown = !passwordShown"
            >
              <EyeOff v-if="passwordShown" /><Eye v-else />
            </IconButton>
            <IconButton
              v-if="draft.password"
              :label="passwordCopied ? t('common.copied') : t('common.copy')"
              @click="copyPassword"
            >
              <Check v-if="passwordCopied" class="text-primary" /><Copy v-else />
            </IconButton>
          </div>
        </FormField>
        <template v-if="!isSelf">
          <fieldset v-if="canReadRoles">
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

      <FormSection v-if="id" :title="t('user.notes')" :hint="t('user.notesHint')">
        <FormField :label="t('user.tags')">
          <TagsEditor v-model="draft.tags" :suggestions="knownTags" :label="t('user.tags')" />
        </FormField>
        <FormField :label="t('user.note')">
          <Textarea v-model="draft.note" rows="3" maxlength="4096" />
        </FormField>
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
          @click="confirmSignOut"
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
          v-if="can(['billing:quota', 'team:manage'])"
          :to="{ name: 'team', params: { id: team.id }, query: { tab: 'quota' } }"
          class="text-primary mt-3 inline-block text-xs font-medium"
        >
          {{ t('user.manageQuota') }}
        </RouterLink>
      </div>
    </template>
  </FormPage>
</template>
