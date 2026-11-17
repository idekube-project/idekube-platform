<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { metaQuery } from '@/api/query'
import ResourceFields, { type ResourceValues } from '@/components/ResourceFields.vue'
import Field from '@/components/ui/Field.vue'
import FormDialog from '@/components/ui/FormDialog.vue'
import Input from '@/components/ui/Input.vue'
import Select from '@/components/ui/Select.vue'
import Switch from '@/components/ui/Switch.vue'
import UsageMeters from '@/components/UsageMeters.vue'
import { useAction } from '@/composables/action'
import { useMe } from '@/composables/me'

const open = defineModel<boolean>('open', { required: true })
const props = defineProps<{ user?: Schemas['UserOut'] }>()

const { t } = useI18n()
const { me } = useMe()
const { data: meta } = useQuery(metaQuery)
const { data: usage } = useQuery({
  queryKey: ['usage', () => props.user?.id],
  queryFn: () =>
    unwrap(api.GET('/v1/users/{user_id}/usage', { params: { path: { user_id: props.user!.id } } })),
  enabled: () => open.value && !!props.user,
})

const form = reactive({
  username: '',
  display_name: '',
  email: '',
  password: '',
  role: 'user',
  active: true,
})
const customQuota = ref(false)
const quota = ref<ResourceValues>({})
const isSelf = computed(() => props.user?.id === me.value?.id)

watch(open, (value) => {
  if (!value) return
  const { user } = props
  Object.assign(form, {
    username: user?.username ?? '',
    display_name: user?.display_name ?? '',
    email: user?.email ?? '',
    password: '',
    role: user?.role ?? 'user',
    active: user?.status !== 'disabled',
  })
  customQuota.value = !!user?.quota
  quota.value = { ...user?.quota }
})
watch(customQuota, (custom) => {
  if (custom && !props.user?.quota) quota.value = { ...usage.value?.quota }
})

const save = useAction(
  () => {
    const { username, active, password, role, ...profile } = form
    const common = { ...profile, email: profile.email || null, password: password || undefined }
    return props.user
      ? unwrap(
          api.PATCH('/v1/users/{user_id}', {
            params: { path: { user_id: props.user.id } },
            body: {
              ...common,
              ...(!isSelf.value && { role, status: active ? 'active' : 'disabled' }),
              quota: customQuota.value ? (quota.value as Schemas['Quota']) : null,
            },
          }),
        )
      : unwrap(api.POST('/v1/users', { body: { ...common, username, role } }))
  },
  {
    invalidate: ['users', 'usage'],
    success: () => t(props.user ? 'user.saved' : 'user.created', { name: form.username }),
    done: () => (open.value = false),
  },
)
</script>

<template>
  <FormDialog
    v-model:open="open"
    :title="user ? t('user.editTitle', { name: user.username }) : t('user.create')"
    :action="user ? t('common.save') : t('user.create')"
    :loading="save.isPending.value"
    @submit="save.mutate()"
  >
    <Field v-if="!user" :label="t('user.username')">
      <Input v-model="form.username" required maxlength="64" autocomplete="off" />
    </Field>
    <div class="grid gap-4 sm:grid-cols-2">
      <Field :label="t('user.displayName')">
        <Input v-model="form.display_name" autocomplete="off" />
      </Field>
      <Field :label="t('user.email')">
        <Input v-model="form.email" type="email" autocomplete="off" />
      </Field>
    </div>
    <Field
      :label="user ? t('user.newPassword') : t('user.password')"
      :hint="user ? t('user.passwordKeep') : t('user.passwordOptional')"
    >
      <Input v-model="form.password" type="password" minlength="8" autocomplete="new-password" />
    </Field>
    <template v-if="!isSelf">
      <Field :label="t('user.role')">
        <Select
          v-model="form.role"
          :options="(meta?.roles ?? []).map((value) => ({ value, label: value }))"
        />
      </Field>
      <label v-if="user" class="flex items-center justify-between gap-4">
        <span class="text-[13px] font-medium">{{ t('user.active') }}</span>
        <Switch v-model="form.active" />
      </label>
    </template>

    <template v-if="user">
      <section v-if="usage" class="border-line rounded-lg border p-4">
        <h3 class="text-muted mb-3 text-xs font-medium">{{ t('usage.title') }}</h3>
        <UsageMeters :usage />
      </section>
      <label class="flex items-center justify-between gap-4">
        <span class="text-[13px] font-medium">{{ t('user.customQuota') }}</span>
        <Switch v-model="customQuota" />
      </label>
      <ResourceFields
        v-if="customQuota"
        v-model="quota"
        :keys="['workspaces', 'cpu_m', 'memory_mb', 'storage_mb', 'gpu']"
      />
    </template>
  </FormDialog>
</template>
