<script setup lang="ts">
import { apiQuery } from '@/api/query'
import { useQuery } from '@tanstack/vue-query'
import { Eye, EyeOff, Pencil, Plus, Trash2, Variable as VariableIcon } from 'lucide-vue-next'
import { computed, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { Button } from '@/components/ui/button'
import FormField from '@/components/common/FormField.vue'
import FormDialog from '@/components/common/FormDialog.vue'
import IconButton from '@/components/common/IconButton.vue'
import { Input } from '@/components/ui/input'
import CheckedInput from '@/components/common/CheckedInput.vue'
import { rules } from '@/lib/rules'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'

type Variable = Schemas['VariableOut']

// The variables of a workspace, of every node of a cluster alike, or, with
// neither, the signed-in user's. Locked, they are shown but not changed here.
const props = defineProps<{
  workspace?: string
  cluster?: string
  title: string
  hint: string
  locked?: boolean
}>()

const { t } = useI18n()
const own = useQuery({
  ...apiQuery('/v1/users/me/variables'),
  enabled: () => !props.workspace && !props.cluster,
})
const ofWorkspace = useQuery({
  ...apiQuery('/v1/workspaces/{workspace_id}/variables', () => ({
    params: { path: { workspace_id: props.workspace ?? '' } },
  })),
  enabled: () => !!props.workspace,
})
const ofCluster = useQuery({
  ...apiQuery('/v1/clusters/{cluster_id}/variables', () => ({
    params: { path: { cluster_id: props.cluster ?? '' } },
  })),
  enabled: () => !!props.cluster,
})
const list = computed(() => (props.workspace ? ofWorkspace : props.cluster ? ofCluster : own))
const shown = ref(new Set<string>())
const toggle = (name: string) =>
  shown.value.has(name) ? shown.value.delete(name) : shown.value.add(name)

const form = reactive({ open: false, editing: false, name: '', value: '' })
const save = useAction(
  () =>
    props.workspace
      ? unwrap(
          api.PUT('/v1/workspaces/{workspace_id}/variables/{name}', {
            params: { path: { workspace_id: props.workspace, name: form.name } },
            body: { value: form.value },
          }),
        )
      : props.cluster
        ? unwrap(
            api.PUT('/v1/clusters/{cluster_id}/variables/{name}', {
              params: { path: { cluster_id: props.cluster, name: form.name } },
              body: { value: form.value },
            }),
          )
        : unwrap(
            api.PUT('/v1/users/me/variables/{name}', {
              params: { path: { name: form.name } },
              body: { value: form.value },
            }),
          ),
  {
    invalidate: ['workspaces', 'clusters', 'users'],
    success: () => t('variables.saved', { name: form.name }),
    done: () => (form.open = false),
  },
)
const remove = useAction(
  (variable: Variable) =>
    props.workspace
      ? unwrap(
          api.DELETE('/v1/workspaces/{workspace_id}/variables/{name}', {
            params: { path: { workspace_id: props.workspace, name: variable.name } },
          }),
        )
      : props.cluster
        ? unwrap(
            api.DELETE('/v1/clusters/{cluster_id}/variables/{name}', {
              params: { path: { cluster_id: props.cluster, name: variable.name } },
            }),
          )
        : unwrap(
            api.DELETE('/v1/users/me/variables/{name}', {
              params: { path: { name: variable.name } },
            }),
          ),
  {
    invalidate: ['workspaces', 'clusters', 'users'],
    success: ({ name }) => t('variables.deleted', { name }),
  },
)
async function confirmRemove(variable: Variable) {
  if (
    await confirm({
      title: t('variables.deleteTitle', { name: variable.name }),
      body: t('variables.deleteBody'),
      action: t('common.delete'),
    })
  )
    remove.mutate(variable)
}
const edit = (variable?: Variable) =>
  Object.assign(form, {
    open: true,
    editing: !!variable,
    name: variable?.name ?? '',
    value: variable?.value ?? '',
  })
</script>

<template>
  <section class="space-y-3">
    <header class="flex flex-wrap items-center gap-3">
      <div class="flex-1">
        <h2 class="text-base font-semibold">{{ title }}</h2>
        <p class="text-muted-foreground">{{ hint }}</p>
      </div>
      <Button v-if="!locked" variant="outline" size="sm" @click="edit()"
        ><Plus />{{ t('variables.add') }}</Button
      >
    </header>
    <p v-if="!list.data.value?.length" class="text-muted-foreground">{{ t('variables.none') }}</p>
    <ul class="space-y-2">
      <li
        v-for="variable in list.data.value"
        :key="variable.name"
        class="bg-muted flex items-center gap-3 rounded-md px-3 py-2"
      >
        <VariableIcon class="text-muted-foreground size-4 shrink-0" aria-hidden="true" />
        <div class="min-w-0 flex-1">
          <p class="truncate font-mono text-xs font-medium">{{ variable.name }}</p>
          <p class="text-muted-foreground truncate font-mono text-xs">
            {{ shown.has(variable.name) ? variable.value : '••••••••' }}
          </p>
        </div>
        <IconButton
          :label="shown.has(variable.name) ? t('variables.hide') : t('variables.show')"
          @click="toggle(variable.name)"
        >
          <EyeOff v-if="shown.has(variable.name)" /><Eye v-else />
        </IconButton>
        <template v-if="!locked">
          <IconButton :label="t('common.edit')" @click="edit(variable)"><Pencil /></IconButton>
          <IconButton :label="t('common.delete')" @click="confirmRemove(variable)"
            ><Trash2
          /></IconButton>
        </template>
      </li>
    </ul>
  </section>

  <FormDialog
    v-model:open="form.open"
    :title="form.editing ? t('variables.edit', { name: form.name }) : t('variables.add')"
    :description="t('variables.applies')"
    :action="t('common.save')"
    :loading="save.isPending.value"
    @submit="save.mutate()"
  >
    <FormField :label="t('common.name')" :hint="t('variables.nameHint')">
      <CheckedInput
        v-model="form.name"
        required
        :disabled="form.editing"
        :rule="rules.variable"
        spellcheck="false"
        class="font-mono"
      />
    </FormField>
    <FormField :label="t('variables.value')" :hint="t('variables.valueHint')">
      <Input
        v-model="form.value"
        maxlength="32768"
        spellcheck="false"
        autocomplete="off"
        class="font-mono"
      />
    </FormField>
  </FormDialog>
</template>
