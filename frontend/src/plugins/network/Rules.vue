<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { CircleAlert } from 'lucide-vue-next'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import NetworkCheck from '@/components/NetworkCheck.vue'
import SideNav from '@/components/ui/SideNav.vue'
import State from '@/components/ui/State.vue'
import { useAction } from '@/composables/action'
import { useQueryParam } from '@/composables/urlState'
import { errorText } from '@/i18n/errors'
import RuleList from './RuleList.vue'

type Rule = Schemas['Rule']

const { t } = useI18n()
const scope = useQueryParam('scope')
const platform = useQuery({
  queryKey: ['settings'],
  queryFn: () => unwrap(api.GET('/v1/settings')),
  select: (all) => (all.find(({ name }) => name === 'network')?.value.rules ?? []) as Rule[],
})
const workers = useQuery({
  queryKey: ['network', 'workers'],
  queryFn: () => unwrap(api.GET('/v1/network/workers')),
})
const worker = computed(() => workers.data.value?.find(({ id }) => id === scope.value))
const scopes = computed(() => [
  { value: '', label: t('plugins.network.platform') },
  ...(workers.data.value ?? []).map(({ id, title, name }) => ({ value: id, label: title || name })),
])

const savePlatform = useAction(
  (rules: Rule[]) =>
    unwrap(
      api.PATCH('/v1/settings/{name}', {
        params: { path: { name: 'network' } },
        body: { rules } as never,
      }),
    ),
  { invalidate: ['settings'], success: () => t('plugins.network.saved') },
)
const saveWorker = useAction(
  (rules: Rule[]) =>
    unwrap(
      api.PUT('/v1/network/workers/{worker_id}', {
        params: { path: { worker_id: worker.value!.id } },
        body: { rules },
      }),
    ),
  { invalidate: ['network'], success: () => t('plugins.network.saved') },
)
</script>

<template>
  <div class="grid items-start gap-5 md:grid-cols-[13rem_1fr]">
    <SideNav v-model="scope" :label="t('plugins.network.scopes')" :items="scopes" />
    <section class="max-w-3xl min-w-0 space-y-4">
      <State
        v-if="platform.error.value || workers.error.value"
        tone="danger"
        :icon="CircleAlert"
        :title="t('plugins.network.loadFailed')"
        :body="errorText(platform.error.value ?? workers.error.value)"
      />
      <template v-else-if="worker">
        <header class="space-y-2">
          <h2 class="text-base font-semibold">{{ worker.title || worker.name }}</h2>
          <p class="text-muted">{{ t('plugins.network.workerOrder') }}</p>
          <p class="flex flex-wrap items-center gap-2">
            <span class="text-muted">{{ t('plugins.network.enforcement') }}</span>
            <NetworkCheck :check="worker.network_policies" />
          </p>
        </header>
        <RuleList
          :key="worker.id"
          :saved="worker.rules"
          :saving="saveWorker.isPending.value"
          @save="saveWorker.mutate($event)"
        />
      </template>
      <template v-else-if="platform.data.value">
        <header class="space-y-2">
          <h2 class="text-base font-semibold">{{ t('plugins.network.platform') }}</h2>
          <p class="text-muted">{{ t('plugins.network.order') }}</p>
        </header>
        <RuleList
          key="platform"
          :saved="platform.data.value"
          :saving="savePlatform.isPending.value"
          @save="savePlatform.mutate($event)"
        />
      </template>
      <p class="text-muted text-xs">{{ t('plugins.network.then') }}</p>
    </section>
  </div>
</template>
