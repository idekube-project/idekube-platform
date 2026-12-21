<script setup lang="ts">
import { useEventListener } from '@vueuse/core'
import { ArrowLeft, CircleAlert } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import { onBeforeRouteLeave, RouterLink, type RouteLocationRaw } from 'vue-router'
import { Button } from '@/components/ui/button'
import State from '@/components/common/State.vue'
import { confirm } from '@/composables/confirm'
import { diagnosticText } from '@/i18n/errors'

const props = defineProps<{
  title: string
  back: RouteLocationRaw
  backLabel: string
  action: string
  ready: boolean
  dirty: boolean
  loading: boolean
  disabled?: boolean
  error?: unknown
  errorTitle?: string
  retry?: () => void
}>()
defineEmits<{ submit: [] }>()

const { t } = useI18n()

onBeforeRouteLeave(
  () =>
    !props.dirty ||
    confirm({
      title: t('form.discardTitle'),
      body: t('form.discardBody'),
      action: t('form.discard'),
    }),
)
useEventListener(window, 'beforeunload', (event) => props.dirty && event.preventDefault())
</script>

<template>
  <div>
    <RouterLink
      :to="back"
      class="text-muted-foreground hover:text-foreground inline-flex items-center gap-1.5"
    >
      <ArrowLeft class="size-4" aria-hidden="true" />{{ backLabel }}
    </RouterLink>
    <h2 class="mt-2 truncate text-xl font-semibold">{{ title }}</h2>
  </div>

  <State
    v-if="error || errorTitle"
    :icon="CircleAlert"
    tone="danger"
    :title="errorTitle ?? t('table.loadFailed')"
    :body="error ? diagnosticText(error) : undefined"
  >
    <Button v-if="retry" variant="outline" @click="retry">{{ t('common.retry') }}</Button>
  </State>
  <template v-else-if="ready">
    <form
      class="grid grid-cols-[minmax(0,1fr)] items-start gap-5 lg:grid-cols-[minmax(0,42rem)_20rem]"
      @submit.prevent="$emit('submit')"
    >
      <div class="space-y-5"><slot /></div>
      <aside class="border-border bg-card space-y-5 rounded-xl border p-5 lg:sticky lg:top-20">
        <slot name="aside" />
        <div class="flex flex-col gap-2">
          <Button type="submit" :loading :disabled>{{ action }}</Button>
          <Button v-if="loading" variant="outline" disabled>{{ t('common.cancel') }}</Button>
          <Button v-else variant="outline" :as="RouterLink" :to="back">
            {{ t('common.cancel') }}
          </Button>
        </div>
      </aside>
    </form>
    <div
      v-if="$slots.after"
      class="mt-5 grid grid-cols-[minmax(0,1fr)] gap-5 lg:grid-cols-[minmax(0,42rem)_20rem]"
    >
      <div class="space-y-5"><slot name="after" /></div>
    </div>
  </template>
  <div v-else class="bg-muted h-64 max-w-2xl animate-pulse rounded-xl" aria-busy="true" />
</template>
