<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { ArrowDown, ArrowUp, Pencil, Plus, ShieldCheck, Trash2 } from 'lucide-vue-next'
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import Field from '@/components/ui/Field.vue'
import FormDialog from '@/components/ui/FormDialog.vue'
import IconButton from '@/components/ui/IconButton.vue'
import Input from '@/components/ui/Input.vue'
import Segmented from '@/components/ui/Segmented.vue'
import Select from '@/components/ui/Select.vue'
import State from '@/components/ui/State.vue'
import { useAction } from '@/composables/action'
import { clone } from '@/lib/schemaForm'
import { traffic } from './text'

type Rule = Schemas['Rule']

const { t } = useI18n()
const { data: saved, error } = useQuery({
  queryKey: ['settings'],
  queryFn: () => unwrap(api.GET('/v1/settings')),
  select: (all) => (all.find(({ name }) => name === 'network')?.value.rules ?? []) as Rule[],
})
const draft = ref<Rule[]>([])
const reset = () => (draft.value = clone(saved.value ?? []))
watch(saved, reset, { immediate: true })
const dirty = computed(() => JSON.stringify(draft.value) !== JSON.stringify(saved.value ?? []))

const save = useAction(
  () =>
    unwrap(
      api.PATCH('/v1/settings/{name}', {
        params: { path: { name: 'network' } },
        body: { rules: draft.value } as never,
      }),
    ),
  { invalidate: ['settings'], success: () => t('plugins.network.saved') },
)

function move(from: number, to: number) {
  const [rule] = draft.value.splice(from, 1)
  draft.value.splice(to, 0, rule!)
}

const blank = (): Rule => ({
  direction: 'egress',
  action: 'deny',
  protocol: 'any',
  ports: '',
  peer: '',
  note: '',
})
const editing = reactive({ open: false, index: -1, rule: blank() })
function edit(index: number) {
  Object.assign(editing, {
    open: true,
    index,
    rule: index < 0 ? blank() : { ...draft.value[index]! },
  })
}
watch(
  () => editing.rule.direction,
  (direction, before) => {
    if (before && direction !== before) editing.rule.peer = direction === 'ingress' ? 'team' : ''
  },
)
function keep() {
  if (editing.index < 0) draft.value.push(editing.rule)
  else draft.value[editing.index] = editing.rule
  editing.open = false
}

const peer = (rule: Rule) =>
  rule.direction === 'ingress'
    ? t(`plugins.network.reachedFrom.${rule.peer}`)
    : t('plugins.network.to', { peer: rule.peer })
</script>

<template>
  <div class="max-w-3xl space-y-4">
    <p class="text-muted">{{ t('plugins.network.order') }}</p>
    <State
      v-if="error"
      tone="danger"
      :icon="ShieldCheck"
      :title="t('plugins.network.loadFailed')"
    />
    <ol v-else class="border-line divide-line divide-y rounded-lg border">
      <li v-for="(rule, i) in draft" :key="i" class="flex items-center gap-3 px-3 py-2">
        <span class="text-muted w-5 text-right font-mono text-xs">{{ i + 1 }}</span>
        <Badge :tone="rule.action === 'allow' ? 'brand' : 'danger'">
          {{ t(`plugins.network.action.${rule.action}`) }}
        </Badge>
        <div class="min-w-0 flex-1">
          <p>{{ peer(rule) }} · {{ traffic(t, rule) }}</p>
          <p v-if="rule.note" class="text-muted truncate text-xs">{{ rule.note }}</p>
        </div>
        <IconButton :label="t('plugins.network.up')" :disabled="i === 0" @click="move(i, i - 1)">
          <ArrowUp />
        </IconButton>
        <IconButton
          :label="t('plugins.network.down')"
          :disabled="i === draft.length - 1"
          @click="move(i, i + 1)"
        >
          <ArrowDown />
        </IconButton>
        <IconButton :label="t('common.edit')" @click="edit(i)"><Pencil /></IconButton>
        <IconButton :label="t('common.delete')" @click="draft.splice(i, 1)"><Trash2 /></IconButton>
      </li>
      <li v-if="!draft.length" class="text-muted px-3 py-4">{{ t('plugins.network.none') }}</li>
    </ol>
    <p class="text-muted text-xs">{{ t('plugins.network.then') }}</p>
    <footer class="flex flex-wrap gap-2">
      <Button @click="edit(-1)"><Plus />{{ t('plugins.network.add') }}</Button>
      <Button class="ml-auto" :disabled="!dirty" @click="reset">{{ t('settings.discard') }}</Button>
      <Button
        variant="primary"
        :disabled="!dirty"
        :loading="save.isPending.value"
        @click="save.mutate()"
      >
        {{ t('common.save') }}
      </Button>
    </footer>

    <FormDialog
      v-model:open="editing.open"
      :title="t('plugins.network.rule')"
      :action="t('plugins.network.keep')"
      :loading="false"
      @submit="keep"
    >
      <Segmented
        v-model="editing.rule.direction"
        :label="t('plugins.network.direction')"
        :options="[
          { value: 'ingress', label: t('plugins.network.ingress') },
          { value: 'egress', label: t('plugins.network.egress') },
        ]"
      />
      <Segmented
        v-model="editing.rule.action"
        :label="t('plugins.network.actionLabel')"
        :options="[
          { value: 'allow', label: t('plugins.network.action.allow') },
          { value: 'deny', label: t('plugins.network.action.deny') },
        ]"
      />
      <Field :label="t('plugins.network.peer')">
        <Select
          v-if="editing.rule.direction === 'ingress'"
          v-model="editing.rule.peer"
          :options="[
            { value: 'team', label: t('plugins.network.from.team') },
            { value: 'workspaces', label: t('plugins.network.from.workspaces') },
          ]"
        />
        <Input v-else v-model="editing.rule.peer" required placeholder="10.0.0.0/8" />
      </Field>
      <div class="grid grid-cols-2 gap-3">
        <Field :label="t('plugins.network.protocol')">
          <Select
            v-model="editing.rule.protocol"
            :options="[
              { value: 'any', label: t('plugins.network.anyProtocol') },
              { value: 'tcp', label: 'TCP' },
              { value: 'udp', label: 'UDP' },
            ]"
          />
        </Field>
        <Field :label="t('plugins.network.ports')" :hint="t('plugins.network.portsHint')">
          <Input
            v-model="editing.rule.ports"
            placeholder="22, 8000-8100"
            pattern="\d{1,5}(-\d{1,5})?"
          />
        </Field>
      </div>
      <Field :label="t('plugins.network.note')">
        <Input v-model="editing.rule.note" maxlength="200" />
      </Field>
    </FormDialog>
  </div>
</template>
