<script setup lang="ts">
import { CircleAlert, LoaderCircle } from 'lucide-vue-next'
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { api, unwrap } from '@/api/client'
import State from '@/components/common/State.vue'
import { errorText } from '@/i18n/errors'

const { t } = useI18n()
const route = useRoute()

function requestedPath() {
  const target = URL.parse(String(route.query.rd ?? ''))
  return target ? target.pathname + target.search : '/'
}

const error = ref<unknown>()

unwrap(
  api.POST('/v1/workspaces/{workspace_id}/session', {
    params: { path: { workspace_id: String(route.params.id) } },
    body: { path: requestedPath() },
  }),
).then(
  ({ url }) => location.replace(url),
  (reason) => (error.value = reason),
)
</script>

<template>
  <div class="flex min-h-dvh items-center justify-center">
    <State
      v-if="error"
      :icon="CircleAlert"
      tone="danger"
      :title="t('workspace.openFailed')"
      :body="errorText(error)"
    >
      <RouterLink :to="{ name: 'workspaces' }" class="text-primary font-medium hover:underline">
        {{ t('workspace.backToList') }}
      </RouterLink>
    </State>
    <p v-else class="text-muted-foreground flex items-center gap-2" role="status">
      <LoaderCircle class="size-4 animate-spin" aria-hidden="true" />{{ t('workspace.opening') }}
    </p>
  </div>
</template>
