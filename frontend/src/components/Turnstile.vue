<script setup lang="ts">
import { CircleAlert } from 'lucide-vue-next'
import { onBeforeUnmount, onMounted, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Button } from '@/components/ui/button'
import { dark } from '@/composables/theme'

// A Cloudflare Turnstile widget; the token it yields is good for one attempt.
const token = defineModel<string>({ required: true })
const props = defineProps<{ siteKey: string; action: string }>()
const emit = defineEmits<{ failed: [] }>()

interface Widget {
  render(element: HTMLElement, options: Record<string, unknown>): string
  reset(id: string): void
  remove(id: string): void
}
declare global {
  interface Window {
    turnstile?: Widget
  }
}

let loading: Promise<Widget> | undefined
function load(): Promise<Widget> {
  if (window.turnstile) return Promise.resolve(window.turnstile)
  loading ??= new Promise((resolve, reject) => {
    const script = document.createElement('script')
    script.src = 'https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit'
    script.async = true
    script.onload = () => {
      if (window.turnstile) {
        resolve(window.turnstile)
      } else {
        loading = undefined
        script.remove()
        reject(new Error('Turnstile did not initialise'))
      }
    }
    script.onerror = () => {
      loading = undefined
      script.remove()
      reject(new Error('Turnstile did not load'))
    }
    document.head.append(script)
  })
  return loading
}

const { t } = useI18n()
const host = useTemplateRef('host')
const failed = ref(false)
let widget: string | undefined
let unmounted = false
let renderSeq = 0

function removeWidget() {
  if (!widget) return
  window.turnstile?.remove(widget)
  widget = undefined
}

async function renderWidget() {
  const seq = ++renderSeq
  removeWidget()
  failed.value = false
  token.value = ''
  try {
    const turnstile = await load()
    if (unmounted || seq !== renderSeq || !host.value) return
    widget = turnstile.render(host.value, {
      sitekey: props.siteKey,
      action: props.action,
      theme: dark.value ? 'dark' : 'light',
      callback: (value: string) => {
        failed.value = false
        token.value = value
      },
      'expired-callback': () => (token.value = ''),
      'error-callback': () => {
        token.value = ''
        failed.value = true
        emit('failed')
      },
    })
  } catch {
    if (unmounted || seq !== renderSeq) return
    token.value = ''
    failed.value = true
    emit('failed')
  }
}

onMounted(() => void renderWidget())

watch(dark, () => {
  if (!unmounted && widget !== undefined) void renderWidget()
})

onBeforeUnmount(() => {
  unmounted = true
  renderSeq++
  removeWidget()
})

defineExpose({
  reset() {
    token.value = ''
    if (failed.value || !widget) void renderWidget()
    else window.turnstile?.reset(widget)
  },
})
</script>

<template>
  <div>
    <div v-show="!failed" ref="host" class="min-h-16.5" />
    <div
      v-if="failed"
      role="alert"
      class="bg-destructive/10 text-destructive flex items-center justify-between gap-3 rounded-lg border border-current/20 px-3 py-2.5 text-sm"
    >
      <div class="flex min-w-0 items-center gap-2">
        <CircleAlert class="size-4 shrink-0" aria-hidden="true" />
        <span>{{ t('common.challengeFailed') }}</span>
      </div>
      <Button type="button" variant="outline" size="xs" class="shrink-0" @click="renderWidget">
        {{ t('common.retry') }}
      </Button>
    </div>
  </div>
</template>
