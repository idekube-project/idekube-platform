<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import {
  Check,
  Copy,
  Eye,
  EyeOff,
  Pencil,
  Plus,
  Trash2,
  Variable as VariableIcon,
} from 'lucide-vue-next'
import { computed, onBeforeUnmount, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import CheckedInput from '@/components/common/CheckedInput.vue'
import FormDialog from '@/components/common/FormDialog.vue'
import FormField from '@/components/common/FormField.vue'
import IconButton from '@/components/common/IconButton.vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { toast } from '@/composables/toast'
import { errorText } from '@/i18n/errors'
import { copyText } from '@/lib/clipboard'
import { rules } from '@/lib/rules'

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
const section = ref<HTMLElement | null>(null)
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

const copiedName = ref('')
const announcement = ref('')
let resetTimer: ReturnType<typeof setTimeout> | undefined

async function copyValue(variable: Variable) {
  const ok = await copyText(variable.value, section.value)
  if (resetTimer) clearTimeout(resetTimer)
  if (ok) {
    copiedName.value = variable.name
    announcement.value = t('common.copied')
    resetTimer = setTimeout(() => {
      copiedName.value = ''
      announcement.value = ''
    }, 2000)
  } else {
    copiedName.value = ''
    announcement.value = t('common.copyFailed')
    toast.error(t('common.copyFailed'))
  }
}

onBeforeUnmount(() => {
  if (resetTimer) clearTimeout(resetTimer)
})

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
  <section ref="section" class="space-y-3">
    <header class="flex flex-wrap items-center gap-3">
      <div class="flex-1">
        <h2 class="text-base font-semibold">{{ title }}</h2>
        <p class="text-muted-foreground">{{ hint }}</p>
      </div>
      <Button v-if="!locked" variant="outline" size="sm" @click="edit()"
        ><Plus />{{ t('variables.add') }}</Button
      >
    </header>
    <div v-if="list.isPending.value && !list.data.value" class="space-y-2" aria-busy="true">
      <Skeleton v-for="n in 2" :key="n" class="h-12 w-full rounded-md" />
    </div>
    <div v-else-if="list.error.value" class="flex flex-wrap items-center gap-3 text-sm">
      <p class="text-destructive flex-1">{{ errorText(list.error.value) }}</p>
      <Button variant="outline" size="sm" @click="list.refetch()">{{ t('common.retry') }}</Button>
    </div>
    <p v-else-if="!list.data.value?.length" class="text-muted-foreground">
      {{ t('variables.none') }}
    </p>
    <ul v-else class="space-y-2">
      <li
        v-for="variable in list.data.value"
        :key="variable.name"
        class="bg-muted flex items-start gap-3 rounded-md px-3 py-2"
      >
        <VariableIcon class="text-muted-foreground mt-1 size-4 shrink-0" aria-hidden="true" />
        <div class="min-w-0 flex-1">
          <p class="truncate font-mono text-xs font-medium">{{ variable.name }}</p>
          <p
            v-if="shown.has(variable.name)"
            class="text-muted-foreground max-h-40 overflow-y-auto font-mono text-xs break-all whitespace-pre-wrap select-all"
          >
            {{ variable.value }}
          </p>
          <p v-else class="text-muted-foreground truncate font-mono text-xs select-none">
            {{ '••••••••' }}
          </p>
        </div>
        <div class="flex shrink-0 items-center gap-0.5">
          <IconButton
            :label="copiedName === variable.name ? t('common.copied') : t('common.copy')"
            @click="copyValue(variable)"
          >
            <Check v-if="copiedName === variable.name" class="text-primary" />
            <Copy v-else />
          </IconButton>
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
        </div>
      </li>
    </ul>
    <span class="sr-only" aria-live="polite">{{ announcement }}</span>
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
