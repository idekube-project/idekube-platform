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
const emit = defineEmits<{ save: [rules: Rule[]]; dirty: [dirty: boolean] }>()
const { t } = useI18n()
const draft = ref<Rule[]>([])
const reset = () => (draft.value = clone(props.saved))
watch(
  () => props.saved,
  (next, prev) => {
    if (!prev || JSON.stringify(draft.value) === JSON.stringify(prev)) {
      draft.value = clone(next)
    }
  },
  { immediate: true },
)
const dirty = computed(() => JSON.stringify(draft.value) !== JSON.stringify(props.saved))
watch(dirty, (value) => emit('dirty', value), { immediate: true })

function move(from: number, to: number) {
  const [rule] = draft.value.splice(from, 1)
  draft.value.splice(to, 0, rule!)
}

function parseIPv4(addr: string): number | null {
  const parts = addr.split('.')
  if (parts.length !== 4) return null
  let value = 0
  for (const part of parts) {
    if (!/^(0|[1-9]\d{0,2})$/.test(part)) return null
    const octet = Number(part)
    if (octet > 255) return null
    value = (value * 256 + octet) >>> 0
  }
  return value
}

function parseIPv6(addr: string): bigint | null {
  if (!addr || addr.includes(':::')) return null
  const halves = addr.split('::')
  if (halves.length > 2) return null
  const left = halves[0] ? halves[0].split(':') : []
  const right = halves.length === 2 && halves[1] ? halves[1].split(':') : []
  if (halves.length === 1 && left.length !== 8) return null
  if (halves.length === 2 && left.length + right.length >= 8) return null
  const groups = [...left, ...Array<string>(8 - left.length - right.length).fill('0'), ...right]
  if (groups.length !== 8) return null
  let value = 0n
  for (const group of groups) {
    if (!/^[0-9a-fA-F]{1,4}$/.test(group)) return null
    value = (value << 16n) | BigInt(parseInt(group, 16))
  }
  return value
}

// Mirrors backend addressBlock: accepts a single IPv4/IPv6 address or a canonical CIDR block.
function validateEgressPeer(raw: string): 'invalid' | 'hostBits' | null {
  const value = raw.trim()
  if (!value) return null
  const slash = value.indexOf('/')
  if (slash !== value.lastIndexOf('/')) return 'invalid'
  const addrPart = slash === -1 ? value : value.slice(0, slash)
  const prefixPart = slash === -1 ? null : value.slice(slash + 1)

  if (addrPart.includes(':')) {
    const ip = parseIPv6(addrPart)
    if (ip === null) return 'invalid'
    if (prefixPart === null) return null
    if (!/^(0|[1-9]\d{0,2})$/.test(prefixPart)) return 'invalid'
    const prefix = Number(prefixPart)
    if (prefix > 128) return 'invalid'
    const hostBits = 128n - BigInt(prefix)
    if (hostBits > 0n && (ip & ((1n << hostBits) - 1n)) !== 0n) return 'hostBits'
    return null
  }

  const ip = parseIPv4(addrPart)
  if (ip === null) return 'invalid'
  if (prefixPart === null) return null
  if (!/^(0|[1-9]\d?)$/.test(prefixPart)) return 'invalid'
  const prefix = Number(prefixPart)
  if (prefix > 32) return 'invalid'
  const mask = prefix === 0 ? 0 : (~0 << (32 - prefix)) >>> 0
  if ((ip & mask) >>> 0 !== ip) return 'hostBits'
  return null
}

function validatePorts(raw: string): boolean {
  const value = raw.trim()
  if (!value) return true
  const match = /^(\d{1,5})(?:-(\d{1,5}))?$/.exec(value)
  if (!match) return false
  const low = Number(match[1])
  const high = match[2] ? Number(match[2]) : low
  return low >= 1 && high <= 65535 && low <= high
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
const peerTouched = ref(false)
const portsTouched = ref(false)

function edit(index: number) {
  peerTouched.value = false
  portsTouched.value = false
  Object.assign(editing, {
    open: true,
    index,
    rule: index < 0 ? blank() : { ...draft.value[index]! },
  })
}
watch(
  () => editing.rule.direction,
  (direction, before) => {
    if (before && direction !== before) {
      peerTouched.value = false
      editing.rule.peer = direction === 'ingress' ? 'team' : ''
    }
  },
)

const peerIssue = computed(() =>
  editing.rule.direction === 'egress' ? validateEgressPeer(editing.rule.peer) : null,
)
const peerError = computed(() => {
  if (!peerTouched.value || !peerIssue.value) return undefined
  return t(
    peerIssue.value === 'hostBits' ? 'modules.network.peerHostBits' : 'modules.network.peerInvalid',
  )
})
const portsInvalid = computed(() => !validatePorts(editing.rule.ports ?? ''))
const portsError = computed(() =>
  portsTouched.value && portsInvalid.value ? t('modules.network.portsInvalid') : undefined,
)

function keep() {
  peerTouched.value = true
  portsTouched.value = true
  if (peerIssue.value || portsInvalid.value) return
  const normalized: Rule = {
    ...editing.rule,
    peer: editing.rule.peer.trim(),
    ports: (editing.rule.ports ?? '').trim(),
  }
  if (editing.index < 0) draft.value.push(normalized)
  else draft.value[editing.index] = normalized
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
      :disabled="!!peerError || !!portsError"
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
      <FormField
        :label="t('modules.network.peer')"
        :hint="editing.rule.direction === 'egress' ? t('modules.network.peerCidrHint') : undefined"
        :error="peerError"
      >
        <OptionSelect
          v-if="editing.rule.direction === 'ingress'"
          v-model="editing.rule.peer"
          :options="[
            { value: 'team', label: t('modules.network.from.team') },
            { value: 'workspaces', label: t('modules.network.from.workspaces') },
          ]"
        />
        <Input
          v-else
          v-model="editing.rule.peer"
          required
          placeholder="10.0.0.0/8"
          @blur="peerTouched = true"
        />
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
        <FormField
          :label="t('modules.network.ports')"
          :hint="t('modules.network.portsHint')"
          :error="portsError"
        >
          <Input
            v-model="editing.rule.ports"
            placeholder="8000-8100"
            pattern="\d{1,5}(-\d{1,5})?"
            @blur="portsTouched = true"
          />
        </FormField>
      </div>
      <FormField :label="t('modules.network.note')">
        <Input v-model="editing.rule.note" maxlength="200" />
      </FormField>
    </FormDialog>
  </div>
</template>
