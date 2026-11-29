<script setup lang="ts">
import {
  ArrowDown,
  ArrowUp,
  ChevronDown,
  ChevronRight,
  CircleAlert,
  Plus,
  Trash2,
  TriangleAlert,
} from 'lucide-vue-next'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Schemas } from '@/api/client'
import CheckedInput from '@/components/common/CheckedInput.vue'
import FormField from '@/components/common/FormField.vue'
import IconButton from '@/components/common/IconButton.vue'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { rules } from '@/lib/rules'
import {
  extractTasks,
  MAX_TASK_SCRIPT_BYTES,
  MAX_TEMPLATE_TASKS,
  patchTasks,
  tasksEqual,
  type TaskDraft,
} from '@/lib/templates'

interface EditableTask extends TaskDraft {
  uid: number
  collapsed: boolean
}

const model = defineModel<string>({ required: true })
const props = defineProps<{ problems?: Schemas['Problem'][] }>()

const { t } = useI18n()
const encoder = new TextEncoder()

let nextUid = 1
const rows = ref<EditableTask[]>([])
const extracted = computed(() => extractTasks(model.value))

watch(
  extracted,
  (next) => {
    if (next.parseError !== null) return
    if (tasksEqual(rows.value, next.tasks)) return
    const prev = rows.value
    rows.value = next.tasks.map((task, index) => ({
      ...task,
      uid: prev[index]?.uid ?? nextUid++,
      collapsed: prev[index]?.collapsed ?? false,
    }))
  },
  { immediate: true },
)

function commit() {
  if (extracted.value.parseError !== null) return
  const plain: TaskDraft[] = rows.value.map(({ name, init, command, root }) => ({
    name,
    init,
    command,
    root,
  }))
  const next = patchTasks(model.value, plain)
  if (next !== model.value) model.value = next
}

function uniqueName(base: string): string {
  const taken = new Set(rows.value.map((r) => r.name))
  if (!taken.has(base)) return base
  for (let i = 2; i < 100; i++) {
    const candidate = `${base}-${i}`
    if (!taken.has(candidate)) return candidate
  }
  return `${base}-${nextUid}`
}

function addTask(preset?: Partial<TaskDraft>) {
  if (rows.value.length >= MAX_TEMPLATE_TASKS || extracted.value.parseError !== null) return
  rows.value.push({
    uid: nextUid++,
    collapsed: false,
    name: uniqueName(preset?.name ?? 'task'),
    init: preset?.init ?? '',
    command: preset?.command ?? '',
    root: preset?.root ?? false,
  })
  commit()
}

function removeTask(index: number) {
  rows.value.splice(index, 1)
  commit()
}

function moveTask(index: number, delta: -1 | 1) {
  const target = index + delta
  if (target < 0 || target >= rows.value.length) return
  const [moved] = rows.value.splice(index, 1)
  rows.value.splice(target, 0, moved!)
  commit()
}

function toggleCollapsed(index: number) {
  const row = rows.value[index]
  if (row) row.collapsed = !row.collapsed
}

function byteLength(text: string): number {
  return encoder.encode(text).length
}

function isDuplicateName(index: number): boolean {
  const name = rows.value[index]?.name
  if (!name) return false
  return rows.value.some((r, i) => i !== index && r.name === name)
}

function taskProblems(index: number): Schemas['Problem'][] {
  const prefix = `tasks.${index}`
  return (props.problems ?? []).filter((p) => p.path === prefix || p.path.startsWith(`${prefix}.`))
}

interface PresetSnippet {
  id: string
  labelKey:
    | 'template.tasks.snippets.copyTemplate'
    | 'template.tasks.snippets.systemSetup'
    | 'template.tasks.snippets.setupPython'
    | 'template.tasks.snippets.devServer'
  task: TaskDraft
}

const presets: PresetSnippet[] = [
  {
    id: 'copy-template',
    labelKey: 'template.tasks.snippets.copyTemplate',
    task: {
      name: 'copy-template',
      root: false,
      init: [
        'set -e',
        'if [ -d /home/idekube/template ] && [ -d /home/idekube/workspace ]; then',
        '  cp -rn /home/idekube/template/. /home/idekube/workspace/',
        'fi',
      ].join('\n'),
      command: '',
    },
  },
  {
    id: 'system-setup',
    labelKey: 'template.tasks.snippets.systemSetup',
    task: {
      name: 'system-setup',
      root: true,
      init: [
        'set -e',
        '# Runs synchronously as root before supervisord starts workspace services.',
        'mkdir -p /etc/idekube',
      ].join('\n'),
      command: '',
    },
  },
  {
    id: 'setup-python',
    labelKey: 'template.tasks.snippets.setupPython',
    task: {
      name: 'setup-python',
      root: false,
      init: [
        'set -e',
        'if [ -f requirements.txt ]; then',
        '  pip install --user -r requirements.txt',
        'fi',
      ].join('\n'),
      command: '',
    },
  },
  {
    id: 'dev-server',
    labelKey: 'template.tasks.snippets.devServer',
    task: {
      name: 'dev-server',
      root: false,
      init: '',
      command: 'python3 -m http.server 8000',
    },
  },
]
</script>

<template>
  <div class="space-y-3">
    <p
      v-if="extracted.parseError"
      role="alert"
      class="bg-warning/10 text-warning flex items-start gap-2.5 rounded-lg p-3 text-sm"
    >
      <TriangleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
      <span>
        {{ t('template.tasks.invalidYaml') }}
        <code class="mt-1 block font-mono text-xs opacity-90">{{ extracted.parseError }}</code>
      </span>
    </p>

    <p
      v-if="extracted.hasCustomEntrypoint && rows.length"
      class="bg-warning/10 text-warning flex items-start gap-2.5 rounded-lg p-3 text-xs"
    >
      <TriangleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
      <span>{{ t('template.tasks.customEntrypointNote') }}</span>
    </p>

    <div
      v-for="(row, index) in rows"
      :key="row.uid"
      class="border-border bg-background/40 space-y-3 rounded-lg border p-3.5"
      :data-task-index="index"
    >
      <div class="flex flex-wrap items-center gap-2">
        <IconButton
          type="button"
          :label="t(row.collapsed ? 'template.tasks.expand' : 'template.tasks.collapse')"
          @click="toggleCollapsed(index)"
        >
          <ChevronRight v-if="row.collapsed" class="size-4" />
          <ChevronDown v-else class="size-4" />
        </IconButton>

        <div class="min-w-40 flex-1 space-y-1">
          <CheckedInput
            :model-value="row.name"
            :rule="rules.label"
            :placeholder="t('template.tasks.namePlaceholder')"
            :aria-label="t('template.tasks.nameLabel')"
            :disabled="!!extracted.parseError"
            class="font-mono text-xs"
            @update:model-value="
              (val) => {
                row.name = val ?? ''
                commit()
              }
            "
          />
          <p v-if="isDuplicateName(index)" class="text-destructive text-xs" role="alert">
            {{ t('template.tasks.duplicateName', { name: row.name }) }}
          </p>
        </div>

        <Badge :variant="row.root ? 'warning' : 'muted'">
          <TriangleAlert v-if="row.root" class="size-3" aria-hidden="true" />
          {{ t(row.root ? 'template.tasks.identityRoot' : 'template.tasks.identityUser') }}
        </Badge>

        <div class="flex items-center gap-0.5">
          <IconButton
            type="button"
            :label="t('template.tasks.moveUp')"
            :disabled="index === 0 || !!extracted.parseError"
            @click="moveTask(index, -1)"
          >
            <ArrowUp class="size-4" />
          </IconButton>
          <IconButton
            type="button"
            :label="t('template.tasks.moveDown')"
            :disabled="index === rows.length - 1 || !!extracted.parseError"
            @click="moveTask(index, 1)"
          >
            <ArrowDown class="size-4" />
          </IconButton>
          <IconButton
            type="button"
            :label="t('template.tasks.remove')"
            :disabled="!!extracted.parseError"
            @click="removeTask(index)"
          >
            <Trash2 class="size-4" />
          </IconButton>
        </div>
      </div>

      <div v-if="!row.collapsed" class="space-y-3 pt-1">
        <label class="flex items-center justify-between gap-4">
          <span>
            <span class="block text-[13px] font-medium">{{ t('template.tasks.rootLabel') }}</span>
            <span class="text-muted-foreground text-xs">{{ t('template.tasks.rootHint') }}</span>
          </span>
          <Switch
            :model-value="row.root"
            :disabled="!!extracted.parseError"
            :aria-label="t('template.tasks.rootLabel')"
            @update:model-value="
              (val) => {
                row.root = Boolean(val)
                commit()
              }
            "
          />
        </label>

        <div
          v-if="row.root"
          role="note"
          class="bg-warning/10 text-warning flex items-start gap-2.5 rounded-lg p-3 text-xs"
        >
          <TriangleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
          <div class="space-y-1">
            <p class="font-medium">{{ t('template.tasks.rootWarningTitle') }}</p>
            <p class="opacity-90">{{ t('template.tasks.rootWarningBody') }}</p>
          </div>
        </div>

        <FormField
          :label="t('template.tasks.initLabel')"
          :hint="t(row.root ? 'template.tasks.initHintRoot' : 'template.tasks.initHintUser')"
        >
          <div class="space-y-1">
            <Textarea
              :model-value="row.init"
              rows="4"
              spellcheck="false"
              :disabled="!!extracted.parseError"
              :placeholder="t('template.tasks.initPlaceholder')"
              class="min-h-20 font-mono text-xs"
              @update:model-value="
                (val) => {
                  row.init = String(val)
                  commit()
                }
              "
            />
            <p
              class="text-right text-xs tabular-nums"
              :class="
                byteLength(row.init) > MAX_TASK_SCRIPT_BYTES
                  ? 'text-destructive'
                  : 'text-muted-foreground'
              "
            >
              {{
                t('template.tasks.bytesCount', {
                  used: byteLength(row.init),
                  max: MAX_TASK_SCRIPT_BYTES,
                })
              }}
            </p>
          </div>
        </FormField>

        <FormField
          :label="t('template.tasks.commandLabel')"
          :hint="t(row.root ? 'template.tasks.commandHintRoot' : 'template.tasks.commandHintUser')"
        >
          <div class="space-y-1">
            <Textarea
              :model-value="row.command"
              rows="3"
              spellcheck="false"
              :disabled="!!extracted.parseError"
              :placeholder="t('template.tasks.commandPlaceholder')"
              class="min-h-16 font-mono text-xs"
              @update:model-value="
                (val) => {
                  row.command = String(val)
                  commit()
                }
              "
            />
            <p
              class="text-right text-xs tabular-nums"
              :class="
                byteLength(row.command) > MAX_TASK_SCRIPT_BYTES
                  ? 'text-destructive'
                  : 'text-muted-foreground'
              "
            >
              {{
                t('template.tasks.bytesCount', {
                  used: byteLength(row.command),
                  max: MAX_TASK_SCRIPT_BYTES,
                })
              }}
            </p>
          </div>
        </FormField>
      </div>

      <ul v-if="taskProblems(index).length" class="space-y-1" aria-live="polite">
        <li
          v-for="(problem, pi) in taskProblems(index)"
          :key="pi"
          class="flex items-start gap-2 text-xs"
          :class="problem.severity === 'error' ? 'text-destructive' : 'text-warning'"
        >
          <component
            :is="problem.severity === 'error' ? CircleAlert : TriangleAlert"
            class="mt-0.5 size-3.5 shrink-0"
            aria-hidden="true"
          />
          <span class="min-w-0">
            <code class="font-mono">{{ problem.path }}</code>
            {{ problem.message }}
          </span>
        </li>
      </ul>
    </div>

    <p v-if="!rows.length && !extracted.parseError" class="text-muted-foreground text-xs">
      {{ t('template.tasks.empty') }}
    </p>

    <div class="flex flex-wrap items-center gap-2 pt-1">
      <Button
        type="button"
        variant="outline"
        size="sm"
        :disabled="rows.length >= MAX_TEMPLATE_TASKS || !!extracted.parseError"
        @click="addTask()"
      >
        <Plus class="size-4" />{{ t('template.tasks.add') }}
      </Button>
      <span class="text-muted-foreground text-xs">{{ t('template.tasks.snippetsLabel') }}</span>
      <Button
        v-for="preset in presets"
        :key="preset.id"
        type="button"
        variant="outline"
        size="sm"
        :disabled="rows.length >= MAX_TEMPLATE_TASKS || !!extracted.parseError"
        @click="addTask(preset.task)"
      >
        <TriangleAlert v-if="preset.task.root" class="text-warning size-3.5" aria-hidden="true" />
        {{ t(preset.labelKey) }}
      </Button>
    </div>
  </div>
</template>
