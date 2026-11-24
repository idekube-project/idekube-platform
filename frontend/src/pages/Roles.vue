<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { Pencil, Plus, ShieldCheck, Trash2 } from 'lucide-vue-next'
import { computed, reactive } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery, rolesQuery } from '@/api/query'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import DataTable from '@/components/common/DataTable.vue'
import FormField from '@/components/common/FormField.vue'
import FormDialog from '@/components/common/FormDialog.vue'
import IconButton from '@/components/common/IconButton.vue'
import { Input } from '@/components/ui/input'
import CheckedInput from '@/components/common/CheckedInput.vue'
import { rules } from '@/lib/rules'
import State from '@/components/common/State.vue'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useMe } from '@/composables/me'
import { allows, type Permission } from '@/lib/permissions'

type Role = Schemas['RoleOut']

const { t, te } = useI18n()
const { me, can } = useMe()
const writable = computed(() => can('role:write'))

const roles = useQuery(rolesQuery)
const catalog = useQuery({
  ...apiQuery('/v1/permissions'),
})
const groups = computed(() => {
  const byArea = new Map<string, Schemas['PermissionOut'][]>()
  for (const permission of catalog.data.value ?? []) {
    const area = permission.name.split(':')[0]!
    byArea.set(area, [...(byArea.get(area) ?? []), permission])
  }
  return [...byArea.entries()]
})
const mine = (permission: string) => allows(me.value?.permissions ?? [], permission as Permission)

const roleName = (name: string) => (te(`roles.names.${name}`) ? t(`roles.names.${name}`) : name)
const roleHint = (role: Role) =>
  role.description || (te(`roles.hints.${role.name}`) ? t(`roles.hints.${role.name}`) : '')

const form = reactive({
  open: false,
  editing: '' as string,
  name: '',
  description: '',
  permissions: [] as string[],
})
function edit(role?: Role) {
  Object.assign(form, {
    open: true,
    editing: role?.name ?? '',
    name: role?.name ?? '',
    description: role?.description ?? '',
    permissions: [...(role?.permissions ?? [])],
  })
}
function toggle(permission: string, on: boolean) {
  form.permissions = on
    ? [...form.permissions, permission]
    : form.permissions.filter((p) => p !== permission)
}
const save = useAction(
  () =>
    form.editing
      ? unwrap(
          api.PATCH('/v1/roles/{role}', {
            params: { path: { role: form.editing } },
            body: { description: form.description, permissions: form.permissions },
          }),
        )
      : unwrap(
          api.POST('/v1/roles', {
            body: { name: form.name, description: form.description, permissions: form.permissions },
          }),
        ),
  {
    invalidate: ['roles'],
    success: () => t('roles.saved', { name: form.name }),
    done: () => (form.open = false),
  },
)
const remove = useAction(
  (role: Role) => unwrap(api.DELETE('/v1/roles/{role}', { params: { path: { role: role.name } } })),
  { invalidate: ['roles', 'users'], success: ({ name }) => t('roles.deleted', { name }) },
)
async function confirmRemove(role: Role) {
  const confirmed = await confirm({
    title: t('roles.deleteTitle', { name: role.name }),
    body: t('roles.deleteBody', role.holders),
    action: t('common.delete'),
  })
  if (confirmed) remove.mutate(role)
}

const columns = computed(() => [
  { key: 'name', label: t('common.name') },
  { key: 'permissions', label: t('roles.permissions'), class: 'hidden md:table-cell' },
  { key: 'holders', label: t('roles.holders'), class: 'hidden sm:table-cell' },
])
</script>

<template>
  <DataTable
    :page="1"
    :columns
    :rows="roles.data.value"
    :row-key="(role) => role.name"
    :row-label="(role) => role.name"
    :total="roles.data.value?.length ?? 0"
    :page-size="1000"
    :error="roles.error.value"
    @retry="roles.refetch()"
  >
    <template #toolbar>
      <p class="text-muted-foreground">{{ t('roles.intro') }}</p>
      <Button v-if="writable" class="ml-auto" @click="edit()">
        <Plus />{{ t('roles.create') }}
      </Button>
    </template>
    <template #cell-name="{ row }">
      <p class="flex items-center gap-2 font-medium">
        {{ roleName(row.name) }}
        <Badge v-if="row.builtin" variant="muted">{{ t('roles.builtin') }}</Badge>
      </p>
      <p class="text-muted-foreground font-mono text-xs">{{ row.name }}</p>
      <p v-if="roleHint(row)" class="text-muted-foreground mt-0.5">{{ roleHint(row) }}</p>
    </template>
    <template #cell-permissions="{ row }">
      <div class="flex flex-wrap gap-1">
        <code
          v-for="permission in row.permissions"
          :key="permission"
          class="bg-muted rounded px-1.5 py-0.5 text-xs"
          >{{ permission === '*' ? t('roles.everything') : permission }}</code
        >
      </div>
    </template>
    <template #cell-holders="{ row }">
      <span class="text-muted-foreground tabular-nums">{{ row.holders }}</span>
    </template>
    <template v-if="writable" #actions="{ row }">
      <template v-if="!row.builtin">
        <IconButton :label="t('common.edit')" @click="edit(row)"><Pencil /></IconButton>
        <IconButton :label="t('common.delete')" @click="confirmRemove(row)"><Trash2 /></IconButton>
      </template>
    </template>
    <template #empty>
      <State :icon="ShieldCheck" :title="t('roles.create')" />
    </template>
  </DataTable>

  <FormDialog
    v-model:open="form.open"
    :title="form.editing ? t('roles.editTitle', { name: form.editing }) : t('roles.create')"
    :action="form.editing ? t('common.save') : t('roles.create')"
    :loading="save.isPending.value"
    @submit="save.mutate()"
  >
    <FormField v-if="!form.editing" :label="t('common.name')" :hint="t('roles.nameHint')">
      <CheckedInput v-model="form.name" required :rule="rules.role" autocomplete="off" />
    </FormField>
    <FormField :label="t('common.description')" :hint="t('form.optional')">
      <Input v-model="form.description" maxlength="512" />
    </FormField>
    <fieldset class="space-y-4">
      <legend class="mb-2 text-[13px] font-medium">{{ t('roles.permissions') }}</legend>
      <div v-for="[area, permissions] in groups" :key="area">
        <p class="text-muted-foreground mb-1.5 text-xs font-medium uppercase">{{ area }}</p>
        <label
          v-for="permission in permissions"
          :key="permission.name"
          class="flex items-start gap-2.5 py-1"
          :class="!mine(permission.name) && 'opacity-50'"
        >
          <Checkbox
            class="mt-0.5"
            :disabled="!mine(permission.name)"
            :model-value="form.permissions.includes(permission.name)"
            @update:model-value="(on) => toggle(permission.name, on === true)"
          />
          <span>
            <code class="text-xs">{{ permission.name }}</code>
            <span class="text-muted-foreground block text-xs">{{ permission.description }}</span>
          </span>
        </label>
      </div>
    </fieldset>
  </FormDialog>
</template>
