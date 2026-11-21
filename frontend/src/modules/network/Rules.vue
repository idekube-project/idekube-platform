<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { CircleAlert, TriangleAlert } from 'lucide-vue-next'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import NetworkCheck from '@/components/NetworkCheck.vue'
import SideNav from '@/components/common/SideNav.vue'
import State from '@/components/common/State.vue'
import { Switch } from '@/components/ui/switch'
import { useAction } from '@/composables/action'
import { useQueryParam } from '@/composables/urlState'
import { errorText } from '@/i18n/errors'
import RuleList from './RuleList.vue'

type Rule = Schemas['Rule']

const { t } = useI18n()
const scope = useQueryParam('scope')
const platform = useQuery({
  ...apiQuery('/v1/settings'),
  select: (all) =>
    all.find(({ name }) => name === 'network')?.value as { isolation: boolean; rules: Rule[] },
})
const workers = useQuery({
  ...apiQuery('/v1/network/workers'),
})
const worker = computed(() => workers.data.value?.find(({ id }) => id === scope.value))
const scopes = computed(() => [
  { value: '', label: t('modules.network.platform') },
  ...(workers.data.value ?? []).map(({ id, title, name }) => ({ value: id, label: title || name })),
])

// Where nothing enforces what the rules say.
const unenforced = computed(() =>
  (workers.data.value ?? [])
    .filter(({ network_policies }) => network_policies?.state === 'unenforced')
    .map(({ title, name }) => title || name),
)

const savePlatform = useAction(
  (body: { isolation?: boolean; rules?: Rule[] }) =>
    unwrap(
      api.PATCH('/v1/settings/{name}', {
        params: { path: { name: 'network' } },
        body: body as never,
      }),
    ),
  { invalidate: ['settings'], success: () => t('modules.network.saved') },
)
const saveWorker = useAction(
  (rules: Rule[]) =>
    unwrap(
      api.PUT('/v1/network/workers/{worker_id}', {
        params: { path: { worker_id: worker.value!.id } },
        body: { rules },
      }),
    ),
  { invalidate: ['network'], success: () => t('modules.network.saved') },
)
</script>

<template>
  <div class="grid items-start gap-5 md:grid-cols-[13rem_1fr]">
    <SideNav v-model="scope" :label="t('modules.network.scopes')" :items="scopes" />
    <section class="max-w-3xl min-w-0 space-y-4">
      <State
        v-if="platform.error.value || workers.error.value"
        tone="danger"
        :icon="CircleAlert"
        :title="t('modules.network.loadFailed')"
        :body="errorText(platform.error.value ?? workers.error.value)"
      />
      <template v-else-if="worker">
        <header class="space-y-2">
          <h2 class="text-base font-semibold">{{ worker.title || worker.name }}</h2>
          <p class="text-muted-foreground">{{ t('modules.network.workerOrder') }}</p>
          <p class="flex flex-wrap items-center gap-2">
            <span class="text-muted-foreground">{{ t('modules.network.enforcement') }}</span>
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
          <h2 class="text-base font-semibold">{{ t('modules.network.platform') }}</h2>
          <p class="text-muted-foreground">{{ t('modules.network.order') }}</p>
        </header>
        <label class="border-border flex items-start justify-between gap-4 rounded-lg border p-3">
          <span>
            <span class="block font-medium">{{ t('modules.network.isolation') }}</span>
            <span class="text-muted-foreground text-xs">{{
              t('modules.network.isolationHint')
            }}</span>
          </span>
          <Switch
            :model-value="platform.data.value.isolation"
            :disabled="savePlatform.isPending.value"
            @update:model-value="savePlatform.mutate({ isolation: $event })"
          />
        </label>
        <p
          v-if="!platform.data.value.isolation"
          class="bg-warning/10 text-warning flex items-start gap-2 rounded-lg p-3"
        >
          <TriangleAlert class="mt-0.5 size-4 shrink-0" />{{ t('modules.network.isolationOff') }}
        </p>
        <p
          v-else-if="unenforced.length"
          class="bg-warning/10 text-warning flex items-start gap-2 rounded-lg p-3"
        >
          <TriangleAlert class="mt-0.5 size-4 shrink-0" />{{
            t('modules.network.unenforcedWorkers', { names: unenforced.join(', ') })
          }}
        </p>
        <RuleList
          key="platform"
          :saved="platform.data.value.rules"
          :saving="savePlatform.isPending.value"
          @save="savePlatform.mutate({ rules: $event })"
        />
      </template>
      <p class="text-muted-foreground text-xs">{{ t('modules.network.then') }}</p>
    </section>
  </div>
</template>
