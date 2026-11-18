<script setup lang="ts">
import { onBeforeUnmount, onMounted, useTemplateRef } from 'vue'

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
  loading ??= new Promise((resolve, reject) => {
    const script = document.createElement('script')
    script.src = 'https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit'
    script.async = true
    script.onload = () => resolve(window.turnstile!)
    script.onerror = () => {
      loading = undefined
      reject(new Error('Turnstile did not load'))
    }
    document.head.append(script)
  })
  return loading
}

const host = useTemplateRef('host')
let widget: string | undefined
onMounted(async () => {
  try {
    const turnstile = await load()
    if (!host.value) return
    widget = turnstile.render(host.value, {
      sitekey: props.siteKey,
      action: props.action,
      theme: document.documentElement.classList.contains('dark') ? 'dark' : 'light',
      callback: (value: string) => (token.value = value),
      'expired-callback': () => (token.value = ''),
      'error-callback': () => {
        token.value = ''
        emit('failed')
      },
    })
  } catch {
    emit('failed')
  }
})
onBeforeUnmount(() => widget && window.turnstile?.remove(widget))

defineExpose({
  reset() {
    token.value = ''
    if (widget) window.turnstile?.reset(widget)
  },
})
</script>

<template>
  <div ref="host" class="min-h-16.5" />
</template>
