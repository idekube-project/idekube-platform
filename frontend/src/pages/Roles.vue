<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { Eye, Pencil, Plus, ShieldCheck, Trash2 } from 'lucide-vue-next'
import { computed, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery, rolesQuery } from '@/api/query'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import DataTable from '@/components/common/DataTable.vue'
import FormField from '@/components/common/FormField.vue'
import FormDialog from '@/components/common/FormDialog.vue'
import IconButton from '@/components/common/IconButton.vue'
import Modal from '@/components/common/Modal.vue'
import SearchInput from '@/components/common/SearchInput.vue'
import { Input } from '@/components/ui/input'
import CheckedInput from '@/components/common/CheckedInput.vue'
import { rules } from '@/lib/rules'
import State from '@/components/common/State.vue'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useMe } from '@/composables/me'
import { allows, type Permission } from '@/lib/permissions'

type Role = Schemas['RoleOut']
type PermissionItem = Schemas['PermissionOut']

const { t, te } = useI18n()
const { me, can } = useMe()
const writable = computed(() => can('role:write'))

const roles = useQuery(rolesQuery)
const catalog = useQuery({
  ...apiQuery('/v1/permissions'),
})
const permissionByName = computed(
  () => new Map<string, PermissionItem>((catalog.data.value ?? []).map((p) => [p.name, p])),
)
const groups = computed(() => {
  const byArea = new Map<string, PermissionItem[]>()
  for (const permission of catalog.data.value ?? []) {
    const area = permission.name.split(':')[0]!
    byArea.set(area, [...(byArea.get(area) ?? []), permission])
  }
  return [...byArea.entries()]
})
const permissionQuery = ref('')
const filteredGroups = computed(() => {
  const q = permissionQuery.value.trim().toLowerCase()
  if (!q) return groups.value
  return groups.value
    .map(([area, permissions]) => {
      if (area.toLowerCase().includes(q)) return [area, permissions] as const
      const matched = permissions.filter(
        (p) => p.name.toLowerCase().includes(q) || p.description.toLowerCase().includes(q),
      )
      return [area, matched] as const
    })
    .filter(([, permissions]) => permissions.length > 0)
})
const mine = (permission: string) => allows(me.value?.permissions ?? [], permission as Permission)

const roleName = (name: string) => (te(`roles.names.${name}`) ? t(`roles.names.${name}`) : name)
const roleHint = (role: Role) =>
  role.description || (te(`roles.hints.${role.name}`) ? t(`roles.hints.${role.name}`) : '')

const inspected = ref<Role>()
const detailOpen = ref(false)
function inspect(role: Role) {
  inspected.value = role
  detailOpen.value = true
}

const form = reactive({
  open: false,
  editing: '' as string,
  name: '',
  description: '',
  permissions: [] as string[],
})
function edit(role?: Role) {
  detailOpen.value = false
  permissionQuery.value = ''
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
    ? [...new Set([...form.permissions, permission])]
    : form.permissions.filter((p) => p !== permission)
}
const grantableIn = (permissions: readonly PermissionItem[]) =>
  permissions.filter((p) => mine(p.name))
const areaAllSelected = (permissions: readonly PermissionItem[]) => {
  const allowed = grantableIn(permissions)
  return allowed.length > 0 && allowed.every((p) => form.permissions.includes(p.name))
}
function toggleArea(permissions: readonly PermissionItem[]) {
  const allowed = grantableIn(permissions).map((p) => p.name)
  if (!allowed.length) return
  if (allowed.every((name) => form.permissions.includes(name))) {
    const drop = new Set<string>(allowed)
    form.permissions = form.permissions.filter((p) => !drop.has(p))
  } else {
    form.permissions = [...new Set([...form.permissions, ...allowed])]
  }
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
    clickable
    @open="inspect"
    @retry="roles.refetch()"
  >
    <template #toolbar>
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
    <template #actions="{ row }">
      <IconButton :label="t('roles.view')" @click.stop="inspect(row)"><Eye /></IconButton>
      <template v-if="writable && !row.builtin">
        <IconButton :label="t('common.edit')" @click.stop="edit(row)"><Pencil /></IconButton>
        <IconButton :label="t('common.delete')" @click.stop="confirmRemove(row)"
          ><Trash2
        /></IconButton>
      </template>
    </template>
    <template #empty>
      <State :icon="ShieldCheck" :title="t('roles.emptyTitle')">
        <Button v-if="writable" @click="edit()"><Plus />{{ t('roles.create') }}</Button>
      </State>
    </template>
  </DataTable>

  <Modal v-model:open="detailOpen" side="right" :title="inspected ? roleName(inspected.name) : ''">
    <div v-if="inspected" class="space-y-5">
      <div class="space-y-1.5">
        <div class="flex flex-wrap items-center gap-2">
          <code class="text-muted-foreground font-mono text-xs">{{ inspected.name }}</code>
          <Badge v-if="inspected.builtin" variant="muted">{{ t('roles.builtin') }}</Badge>
          <span class="text-muted-foreground text-xs tabular-nums">
            · {{ t('roles.holders') }}: {{ inspected.holders }}
          </span>
        </div>
        <p v-if="roleHint(inspected)" class="text-muted-foreground text-sm">
          {{ roleHint(inspected) }}
        </p>
      </div>
      <div class="space-y-2">
        <h3 class="text-sm font-medium">{{ t('roles.permissions') }}</h3>
        <ul v-if="inspected.permissions.length" class="space-y-2">
          <li
            v-for="permission in inspected.permissions"
            :key="permission"
            class="bg-muted rounded-md px-3 py-2"
          >
            <code class="text-xs font-medium">{{
              permission === '*' ? t('roles.everything') : permission
            }}</code>
            <p
              v-if="permissionByName.get(permission)?.description"
              class="text-muted-foreground mt-0.5 text-xs"
            >
              {{ permissionByName.get(permission)?.description }}
            </p>
          </li>
        </ul>
        <p v-else class="text-muted-foreground text-sm">{{ t('form.none') }}</p>
      </div>
      <footer v-if="writable && !inspected.builtin" class="flex gap-2">
        <Button @click="edit(inspected)"><Pencil />{{ t('common.edit') }}</Button>
      </footer>
    </div>
  </Modal>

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
    <fieldset class="space-y-3">
      <legend class="mb-1 text-[13px] font-medium">{{ t('roles.permissions') }}</legend>
      <SearchInput v-model="permissionQuery" :placeholder="t('roles.searchPermissions')" />
      <p v-if="!filteredGroups.length" class="text-muted-foreground py-2 text-xs">
        {{ t('roles.noMatchingPermissions') }}
      </p>
      <div v-else class="max-h-72 space-y-4 overflow-y-auto pr-1">
        <div v-for="[area, permissions] in filteredGroups" :key="area">
          <div class="mb-1.5 flex items-center justify-between gap-2">
            <p class="text-muted-foreground text-xs font-medium uppercase">{{ area }}</p>
            <Button
              v-if="grantableIn(permissions).length"
              type="button"
              variant="ghost"
              size="xs"
              class="h-6 px-2 text-xs"
              @click="toggleArea(permissions)"
            >
              {{ areaAllSelected(permissions) ? t('roles.clearArea') : t('roles.selectArea') }}
            </Button>
          </div>
          <template v-for="permission in permissions" :key="permission.name">
            <Tooltip v-if="!mine(permission.name)">
              <TooltipTrigger as-child>
                <label
                  class="flex cursor-not-allowed items-start gap-2.5 py-1 opacity-50"
                  :title="t('roles.cannotGrant')"
                >
                  <Checkbox
                    class="mt-0.5"
                    disabled
                    :model-value="form.permissions.includes(permission.name)"
                  />
                  <span>
                    <code class="text-xs">{{ permission.name }}</code>
                    <span class="text-muted-foreground block text-xs">{{
                      permission.description
                    }}</span>
                  </span>
                </label>
              </TooltipTrigger>
              <TooltipContent>{{ t('roles.cannotGrant') }}</TooltipContent>
            </Tooltip>
            <label v-else class="flex items-start gap-2.5 py-1">
              <Checkbox
                class="mt-0.5"
                :model-value="form.permissions.includes(permission.name)"
                @update:model-value="(on) => toggle(permission.name, on === true)"
              />
              <span>
                <code class="text-xs">{{ permission.name }}</code>
                <span class="text-muted-foreground block text-xs">{{
                  permission.description
                }}</span>
              </span>
            </label>
          </template>
        </div>
      </div>
    </fieldset>
  </FormDialog>
</template>
