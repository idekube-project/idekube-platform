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

type WidgetState =
  | { status: 'loading'; seq: number }
  | { status: 'ready'; seq: number; widgetId: string }
  | { status: 'failed'; seq: number }
  | { status: 'unmounted' }

const { t } = useI18n()
const host = useTemplateRef('host')
const state = ref<WidgetState>({ status: 'loading', seq: 0 })
let nextSeq = 0

function removeActiveWidget() {
  if (state.value.status === 'ready') {
    window.turnstile?.remove(state.value.widgetId)
  }
}

function isCurrent(seq: number): boolean {
  return (
    (state.value.status === 'ready' || state.value.status === 'loading') && state.value.seq === seq
  )
}

async function renderWidget() {
  if (state.value.status === 'unmounted') return
  removeActiveWidget()
  const seq = ++nextSeq
  state.value = { status: 'loading', seq }
  token.value = ''
  try {
    const turnstile = await load()
    if (!isCurrent(seq) || !host.value) return
    const widgetId = turnstile.render(host.value, {
      sitekey: props.siteKey,
      action: props.action,
      theme: dark.value ? 'dark' : 'light',
      callback: (value: string) => {
        if (!isCurrent(seq)) return
        token.value = value
      },
      'expired-callback': () => {
        if (!isCurrent(seq)) return
        token.value = ''
      },
      'error-callback': () => {
        if (!isCurrent(seq)) return
        const widget = state.value
        state.value = { status: 'failed', seq }
        if (widget.status === 'ready') turnstile.remove(widget.widgetId)
        token.value = ''
        emit('failed')
      },
    })
    if (!isCurrent(seq)) {
      turnstile.remove(widgetId)
      return
    }
    state.value = { status: 'ready', seq, widgetId }
  } catch {
    if (!isCurrent(seq)) return
    token.value = ''
    state.value = { status: 'failed', seq }
    emit('failed')
  }
}

onMounted(() => void renderWidget())

watch(dark, () => {
  if (state.value.status === 'ready') void renderWidget()
})

onBeforeUnmount(() => {
  removeActiveWidget()
  state.value = { status: 'unmounted' }
})

defineExpose({
  reset() {
    if (state.value.status === 'unmounted') return
    token.value = ''
    if (state.value.status === 'ready') {
      window.turnstile?.reset(state.value.widgetId)
    } else {
      void renderWidget()
    }
  },
})
</script>

<template>
  <div>
    <div v-show="state.status !== 'failed'" ref="host" class="min-h-16.5" />
    <div
      v-if="state.status === 'failed'"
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
