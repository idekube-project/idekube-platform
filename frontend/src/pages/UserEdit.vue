<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { api, unwrap, type Schemas } from '@/api/client'
import { metaQuery } from '@/api/query'
import FormPage from '@/components/FormPage.vue'
import FormSection from '@/components/FormSection.vue'
import ResourceFields, { type ResourceValues } from '@/components/ResourceFields.vue'
import Field from '@/components/ui/Field.vue'
import Input from '@/components/ui/Input.vue'
import Select from '@/components/ui/Select.vue'
import Switch from '@/components/ui/Switch.vue'
import UsageMeters from '@/components/UsageMeters.vue'
import { useAction } from '@/composables/action'
import { useDraft } from '@/composables/draft'
import { useMe } from '@/composables/me'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const { me } = useMe()
const id = route.params.id as string | undefined
const path = { user_id: id! }

const { data: meta } = useQuery(metaQuery)
const { data: user, error } = useQuery({
  queryKey: ['users', 'detail', id],
  queryFn: () => unwrap(api.GET('/v1/users/{user_id}', { params: { path } })),
  enabled: !!id,
})
const { data: usage } = useQuery({
  queryKey: ['usage', id],
  queryFn: () => unwrap(api.GET('/v1/users/{user_id}/usage', { params: { path } })),
  enabled: !!id,
})
const isSelf = computed(() => id === me.value?.id)

interface Draft {
  username: string
  display_name: string
  email: string
  password: string
  role: string
  active: boolean
  customQuota: boolean
  quota: ResourceValues
}
const { draft, dirty, settle } = useDraft<Draft>(() => {
  const blank = { username: '', display_name: '', email: '', role: 'user', active: true }
  const account = id ? user.value : blank
  return (
    account && {
      username: account.username,
      display_name: account.display_name,
      email: account.email ?? '',
      password: '',
      role: account.role,
      active: !user.value || user.value.status !== 'disabled',
      customQuota: !!user.value?.quota,
      quota: { ...user.value?.quota },
    }
  )
})
watch(
  () => draft.value?.customQuota,
  (custom) => {
    if (custom && !Object.keys(draft.value!.quota).length)
      draft.value!.quota = { ...usage.value?.quota }
  },
)

const back = { name: 'users' }
const save = useAction(
  () => {
    const { username, display_name, email, password, role, active, customQuota, quota } =
      draft.value!
    const common = { display_name, email: email || null, password: password || undefined }
    return id
      ? unwrap(
          api.PATCH('/v1/users/{user_id}', {
            params: { path },
            body: {
              ...common,
              ...(!isSelf.value && { role, status: active ? 'active' : 'disabled' }),
              quota: customQuota ? (quota as Schemas['Quota']) : null,
            },
          }),
        )
      : unwrap(api.POST('/v1/users', { body: { ...common, username, role } }))
  },
  {
    invalidate: ['users', 'usage'],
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
        <Field v-if="!id" :label="t('user.username')">
          <Input v-model="draft.username" required maxlength="64" autocomplete="off" />
        </Field>
        <div class="grid gap-4 sm:grid-cols-2">
          <Field :label="t('user.displayName')">
            <Input v-model="draft.display_name" autocomplete="off" />
          </Field>
          <Field :label="t('user.email')">
            <Input v-model="draft.email" type="email" autocomplete="off" />
          </Field>
        </div>
      </FormSection>

      <FormSection :title="t('user.access')">
        <Field
          :label="id ? t('user.newPassword') : t('user.password')"
          :hint="id ? t('user.passwordKeep') : t('user.passwordOptional')"
        >
          <Input
            v-model="draft.password"
            type="password"
            minlength="8"
            autocomplete="new-password"
          />
        </Field>
        <template v-if="!isSelf">
          <Field :label="t('user.role')">
            <Select
              v-model="draft.role"
              :options="(meta?.roles ?? []).map((value) => ({ value, label: value }))"
            />
          </Field>
          <label v-if="id" class="flex items-center justify-between gap-4">
            <span class="text-[13px] font-medium">{{ t('user.active') }}</span>
            <Switch v-model="draft.active" />
          </label>
        </template>
      </FormSection>

      <FormSection v-if="id" :title="t('user.quota')">
        <label class="flex items-center justify-between gap-4">
          <span class="text-[13px] font-medium">{{ t('user.customQuota') }}</span>
          <Switch v-model="draft.customQuota" />
        </label>
        <ResourceFields
          v-if="draft.customQuota"
          v-model="draft.quota"
          :keys="['workspaces', 'cpu_m', 'memory_mb', 'storage_mb', 'gpu']"
        />
      </FormSection>
    </template>

    <template #aside>
      <div v-if="usage">
        <h3 class="text-muted mb-3 text-xs">{{ t('usage.title') }}</h3>
        <UsageMeters :usage />
      </div>
    </template>
  </FormPage>
</template>
