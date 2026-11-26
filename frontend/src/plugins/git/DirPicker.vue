<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import OptionSelect from '@/components/common/OptionSelect.vue'
import { Input } from '@/components/ui/input'
import {
  CUSTOM_MOUNT,
  joinCloneDir,
  repoNameFromUrl,
  splitCloneDir,
  writableMounts,
  type MountOption,
} from './mounts'

const dir = defineModel<string>({ default: '' })
const props = defineProps<{
  mounts?: MountOption[]
  repoUrl?: string
  disabled?: boolean
}>()

const { t } = useI18n()

const available = computed(() => writableMounts(props.mounts))
const initial = splitCloneDir(dir.value, available.value)
const mount = ref(initial.mount)
const sub = ref(initial.sub)

const options = computed(() => [
  { value: '', label: t('modules.git.homeMount') },
  ...available.value.map((m) => ({
    value: m.path,
    label: m.name ? `${m.path} · ${m.name}` : m.path,
  })),
  { value: CUSTOM_MOUNT, label: t('modules.git.customPath') },
])

let internal = false

function emitJoined() {
  const next = joinCloneDir(mount.value, sub.value, props.repoUrl)
  if (next !== dir.value) {
    internal = true
    dir.value = next
  }
}

watch(dir, (value) => {
  if (internal) {
    internal = false
    return
  }
  // Keep an explicit mount choice when the user picked a mount before entering a URL.
  if (
    !value &&
    mount.value &&
    mount.value !== CUSTOM_MOUNT &&
    !sub.value &&
    !repoNameFromUrl(props.repoUrl ?? '')
  ) {
    return
  }
  const parsed = splitCloneDir(value, available.value)
  mount.value = parsed.mount
  sub.value = parsed.sub
})

// Re-derive /<mount>/<repo-name> when the URL changes while a volume is picked and sub is blank.
watch(
  () => props.repoUrl,
  () => {
    if (mount.value && mount.value !== CUSTOM_MOUNT && !sub.value) emitJoined()
  },
)

// When a mount option is added/removed externally, re-classify custom paths if they now match.
watch(available, (list) => {
  if (mount.value === CUSTOM_MOUNT && dir.value) {
    const parsed = splitCloneDir(dir.value, list)
    if (parsed.mount !== CUSTOM_MOUNT) {
      mount.value = parsed.mount
      sub.value = parsed.sub
    }
  }
})

function onMountChange(next: string) {
  const prev = mount.value
  mount.value = next
  if (next === CUSTOM_MOUNT) {
    if (prev && prev !== CUSTOM_MOUNT) {
      sub.value = joinCloneDir(prev, sub.value, props.repoUrl) || `${prev}/`
    } else if (sub.value && !sub.value.startsWith('/')) {
      sub.value = `/${sub.value}`
    }
  } else if (prev === CUSTOM_MOUNT) {
    const clean = sub.value.replace(/^\/+/, '')
    sub.value = clean.split('/').pop() ?? ''
  }
  emitJoined()
}

function onSubInput(value: string | number | null) {
  const text = value == null ? '' : String(value)
  // Pasting or typing an absolute path while Home is selected switches the base mount.
  if (!mount.value && text.trim().startsWith('/')) {
    const parsed = splitCloneDir(text, available.value)
    if (parsed.mount) {
      mount.value = parsed.mount
      sub.value = parsed.sub
    } else {
      mount.value = CUSTOM_MOUNT
      sub.value = '/'
    }
  } else {
    sub.value = text
  }
  emitJoined()
}

const subPlaceholder = computed(() => {
  if (mount.value === CUSTOM_MOUNT) return t('modules.git.customPathPlaceholder')
  return repoNameFromUrl(props.repoUrl ?? '') || t('modules.git.dir')
})
</script>

<template>
  <div class="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-1.5 sm:grid-cols-[11rem_minmax(0,1fr)]">
    <OptionSelect
      :model-value="mount"
      class="min-w-0"
      :aria-label="t('modules.git.mountPoint')"
      :disabled
      :options
      @update:model-value="onMountChange"
    />
    <Input
      :model-value="sub"
      class="min-w-0 font-mono text-xs"
      :disabled
      :placeholder="subPlaceholder"
      :aria-label="t('modules.git.dir')"
      @update:model-value="onSubInput"
    />
  </div>
</template>
