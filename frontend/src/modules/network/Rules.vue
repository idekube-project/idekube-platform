<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { useEventListener } from '@vueuse/core'
import { CircleAlert, TriangleAlert } from 'lucide-vue-next'
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { onBeforeRouteLeave, onBeforeRouteUpdate } from 'vue-router'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import NetworkCheck from '@/components/NetworkCheck.vue'
import SideNav from '@/components/common/SideNav.vue'
import State from '@/components/common/State.vue'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/switch'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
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

const listDirty = ref(false)
const confirmDiscard = () =>
  confirm({
    title: t('form.discardTitle'),
    body: t('form.discardBody'),
    action: t('form.discard'),
  })

let allowScopeSwitch = false
async function selectScope(next: string) {
  if (next === scope.value) return
  if (listDirty.value && !(await confirmDiscard())) return
  allowScopeSwitch = true
  listDirty.value = false
  scope.value = next
}

onBeforeRouteUpdate((to, from) => {
  if (allowScopeSwitch) {
    allowScopeSwitch = false
    return true
  }
  if (to.query.scope === from.query.scope || !listDirty.value) return true
  return confirmDiscard()
})
onBeforeRouteLeave(() => !listDirty.value || confirmDiscard())
useEventListener(window, 'beforeunload', (event) => listDirty.value && event.preventDefault())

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

async function toggleIsolation(next: boolean) {
  const confirmed = await confirm({
    title: t(next ? 'modules.network.isolationOnTitle' : 'modules.network.isolationOffTitle'),
    body: t(next ? 'modules.network.isolationOnBody' : 'modules.network.isolationOffBody'),
    action: t(next ? 'modules.network.isolationOnAction' : 'modules.network.isolationOffAction'),
  })
  if (confirmed) savePlatform.mutate({ isolation: next })
}

function retry() {
  void platform.refetch()
  void workers.refetch()
}
</script>

<template>
  <div class="grid items-start gap-5 md:grid-cols-[13rem_1fr]">
    <SideNav
      :model-value="scope"
      :label="t('modules.network.scopes')"
      :items="scopes"
      @update:model-value="selectScope"
    />
    <section class="max-w-3xl min-w-0 space-y-4">
      <State
        v-if="platform.error.value || workers.error.value"
        tone="danger"
        :icon="CircleAlert"
        :title="t('modules.network.loadFailed')"
        :body="errorText(platform.error.value ?? workers.error.value)"
      >
        <Button variant="outline" size="sm" @click="retry">{{ t('common.retry') }}</Button>
      </State>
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
          @dirty="listDirty = $event"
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
            @update:model-value="toggleIsolation"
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
          @dirty="listDirty = $event"
          @save="savePlatform.mutate({ rules: $event })"
        />
      </template>
      <p class="text-muted-foreground text-xs">{{ t('modules.network.then') }}</p>
    </section>
  </div>
</template>
