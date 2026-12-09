<script setup lang="ts">
import { Check, Copy, Download, Eye, EyeOff } from 'lucide-vue-next'
import { computed, onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import IconButton from '@/components/common/IconButton.vue'
import { toast } from '@/composables/toast'
import { copyText, downloadText } from '@/lib/clipboard'

const props = defineProps<{
  text: string
  maxHeight?: string
  inline?: boolean
  secret?: boolean
  downloadName?: string
  label?: string
}>()

const { t } = useI18n()
const root = ref<HTMLElement | null>(null)
const copied = ref(false)
const revealed = ref(false)
const announcement = ref('')
let resetTimer: ReturnType<typeof setTimeout> | undefined

const masked = computed(() => !!props.secret && !revealed.value)
const display = computed(() => (masked.value ? '••••••••••••' : props.text))
const copyLabel = computed(() =>
  copied.value ? t('common.copied') : (props.label ?? t('common.copy')),
)

async function handleCopy() {
  const ok = await copyText(props.text, root.value)
  if (resetTimer) clearTimeout(resetTimer)
  if (ok) {
    copied.value = true
    announcement.value = t('common.copied')
    resetTimer = setTimeout(() => {
      copied.value = false
      announcement.value = ''
    }, 2000)
  } else {
    copied.value = false
    announcement.value = t('common.copyFailed')
    toast.error(t('common.copyFailed'))
  }
}

function handleDownload() {
  if (props.downloadName) downloadText(props.downloadName, props.text)
}

onBeforeUnmount(() => {
  if (resetTimer) clearTimeout(resetTimer)
})
</script>

<template>
  <div
    ref="root"
    class="border-border bg-background flex min-w-0 gap-1 rounded-lg border py-1 pr-1 pl-3"
    :class="inline ? 'items-center' : 'items-start'"
  >
    <code
      v-if="inline"
      class="min-w-0 flex-1 py-1 font-mono text-xs leading-5 break-all"
      :class="masked ? 'select-none' : 'select-all'"
      >{{ display }}</code
    >
    <pre
      v-else
      class="min-w-0 flex-1 overflow-auto py-1.5 font-mono text-xs leading-5"
      :class="[props.maxHeight, masked && 'select-none']"
      >{{ display }}</pre>
    <div class="flex shrink-0 items-center gap-0.5">
      <IconButton
        v-if="secret"
        :label="revealed ? t('common.hide') : t('common.show')"
        @click="revealed = !revealed"
      >
        <EyeOff v-if="revealed" /><Eye v-else />
      </IconButton>
      <IconButton v-if="downloadName" :label="t('common.download')" @click="handleDownload">
        <Download />
      </IconButton>
      <IconButton :label="copyLabel" @click="handleCopy">
        <Check v-if="copied" class="text-primary" /><Copy v-else />
      </IconButton>
    </div>
    <span class="sr-only" aria-live="polite">{{ announcement }}</span>
  </div>
</template>
