<script setup lang="ts">
import { ArrowDown, ArrowUp, Pencil, Plus, Trash2 } from 'lucide-vue-next'
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Schemas } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import FormField from '@/components/common/FormField.vue'
import FormDialog from '@/components/common/FormDialog.vue'
import IconButton from '@/components/common/IconButton.vue'
import { Input } from '@/components/ui/input'
import Segmented from '@/components/common/Segmented.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import { clone } from '@/lib/schemaForm'
import { traffic } from './text'

type Rule = Schemas['Rule']

const props = defineProps<{ saved: Rule[]; saving: boolean }>()
const emit = defineEmits<{ save: [rules: Rule[]] }>()
const { t } = useI18n()
const draft = ref<Rule[]>([])
const reset = () => (draft.value = clone(props.saved))
watch(() => props.saved, reset, { immediate: true })
const dirty = computed(() => JSON.stringify(draft.value) !== JSON.stringify(props.saved))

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
    ? t(`modules.network.reachedFrom.${rule.peer}`)
    : t('modules.network.to', { peer: rule.peer })
</script>

<template>
  <div class="space-y-4">
    <ol class="border-border divide-border divide-y rounded-lg border">
      <li v-for="(rule, i) in draft" :key="i" class="flex items-center gap-3 px-3 py-2">
        <span class="text-muted-foreground w-5 text-right font-mono text-xs">{{ i + 1 }}</span>
        <Badge :variant="rule.action === 'allow' ? 'soft' : 'danger'">
          {{ t(`modules.network.action.${rule.action}`) }}
        </Badge>
        <div class="min-w-0 flex-1">
          <p>{{ peer(rule) }} · {{ traffic(t, rule) }}</p>
          <p v-if="rule.note" class="text-muted-foreground truncate text-xs">{{ rule.note }}</p>
        </div>
        <IconButton :label="t('modules.network.up')" :disabled="i === 0" @click="move(i, i - 1)">
          <ArrowUp />
        </IconButton>
        <IconButton
          :label="t('modules.network.down')"
          :disabled="i === draft.length - 1"
          @click="move(i, i + 1)"
        >
          <ArrowDown />
        </IconButton>
        <IconButton :label="t('common.edit')" @click="edit(i)"><Pencil /></IconButton>
        <IconButton :label="t('common.delete')" @click="draft.splice(i, 1)"><Trash2 /></IconButton>
      </li>
      <li v-if="!draft.length" class="text-muted-foreground px-3 py-4">
        {{ t('modules.network.none') }}
      </li>
    </ol>
    <footer class="flex flex-wrap gap-2">
      <Button variant="outline" @click="edit(-1)"><Plus />{{ t('modules.network.add') }}</Button>
      <Button variant="outline" class="ml-auto" :disabled="!dirty" @click="reset">{{
        t('settings.discard')
      }}</Button>
      <Button :disabled="!dirty" :loading="saving" @click="emit('save', draft)">
        {{ t('common.save') }}
      </Button>
    </footer>

    <FormDialog
      v-model:open="editing.open"
      :title="t('modules.network.rule')"
      :action="t('modules.network.keep')"
      :loading="false"
      @submit="keep"
    >
      <Segmented
        v-model="editing.rule.direction"
        :label="t('modules.network.direction')"
        :options="[
          { value: 'ingress', label: t('modules.network.ingress') },
          { value: 'egress', label: t('modules.network.egress') },
        ]"
      />
      <Segmented
        v-model="editing.rule.action"
        :label="t('modules.network.actionLabel')"
        :options="[
          { value: 'allow', label: t('modules.network.action.allow') },
          { value: 'deny', label: t('modules.network.action.deny') },
        ]"
      />
      <FormField :label="t('modules.network.peer')">
        <OptionSelect
          v-if="editing.rule.direction === 'ingress'"
          v-model="editing.rule.peer"
          :options="[
            { value: 'team', label: t('modules.network.from.team') },
            { value: 'workspaces', label: t('modules.network.from.workspaces') },
          ]"
        />
        <Input v-else v-model="editing.rule.peer" required placeholder="10.0.0.0/8" />
      </FormField>
      <div class="grid grid-cols-2 gap-3">
        <FormField :label="t('modules.network.protocol')">
          <OptionSelect
            v-model="editing.rule.protocol"
            :options="[
              { value: 'any', label: t('modules.network.anyProtocol') },
              { value: 'tcp', label: 'TCP' },
              { value: 'udp', label: 'UDP' },
            ]"
          />
        </FormField>
        <FormField :label="t('modules.network.ports')" :hint="t('modules.network.portsHint')">
          <Input
            v-model="editing.rule.ports"
            placeholder="22, 8000-8100"
            pattern="\d{1,5}(-\d{1,5})?"
          />
        </FormField>
      </div>
      <FormField :label="t('modules.network.note')">
        <Input v-model="editing.rule.note" maxlength="200" />
      </FormField>
    </FormDialog>
  </div>
</template>
