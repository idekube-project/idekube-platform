<script setup lang="ts">
import { useInfiniteQuery, useQuery } from '@tanstack/vue-query'
import { refDebounced } from '@vueuse/core'
import { Plus, TriangleAlert, X } from 'lucide-vue-next'
import { computed, reactive, ref, shallowReactive, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiInfiniteQuery, apiQuery } from '@/api/query'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import IconButton from '@/components/common/IconButton.vue'
import { Input } from '@/components/ui/input'
import OptionSelect from '@/components/common/OptionSelect.vue'
import SearchSelect from '@/components/common/SearchSelect.vue'
import { Skeleton } from '@/components/ui/skeleton'
import { useAction } from '@/composables/action'
import { errorText } from '@/i18n/errors'
import { traffic } from './text'

// Who of its team reaches a workspace, or every node of a cluster alike,
// which reach each other: apart. Locked, the rules are shown, not changed.
const props = defineProps<{
  owner: { kind: 'workspace' | 'cluster'; id: string }
  team: string
  apart: string[]
  locked?: boolean
  card?: boolean
}>()
const { t } = useI18n()
const ofWorkspace = useQuery({
  ...apiQuery('/v1/workspaces/{workspace_id}/network', () => ({
    params: { path: { workspace_id: props.owner.id } },
  })),
  enabled: () => props.owner.kind === 'workspace',
})
const ofCluster = useQuery({
  ...apiQuery('/v1/clusters/{cluster_id}/network', () => ({
    params: { path: { cluster_id: props.owner.id } },
  })),
  enabled: () => props.owner.kind === 'cluster',
})
const network = computed(() =>
  props.owner.kind === 'workspace' ? ofWorkspace.data.value : ofCluster.data.value,
)
const networkError = computed(() =>
  props.owner.kind === 'workspace' ? ofWorkspace.error.value : ofCluster.error.value,
)
const networkPending = computed(() =>
  props.owner.kind === 'workspace' ? ofWorkspace.isPending.value : ofCluster.isPending.value,
)
const refetchNetwork = () =>
  props.owner.kind === 'workspace' ? ofWorkspace.refetch() : ofCluster.refetch()

const peerSearch = ref('')
const debouncedPeerSearch = refDebounced(peerSearch, 200)
const peerPageSize = 50
const peersQuery = useInfiniteQuery({
  ...apiInfiniteQuery(
    '/v1/workspaces',
    () => ({
      params: {
        query: {
          team_id: props.team,
          q: debouncedPeerSearch.value || undefined,
        },
      },
    }),
    peerPageSize,
  ),
  enabled: computed(() => !!props.team && !props.locked),
})

const knownPeers = shallowReactive(new Map<string, string>())
const peers = computed(() => {
  const seen = new Set<string>()
  const options: { value: string; label: string }[] = []
  for (const page of peersQuery.data.value?.pages ?? []) {
    for (const item of page.items) {
      if (seen.has(item.id) || props.apart.includes(item.id)) continue
      seen.add(item.id)
      options.push({ value: item.id, label: item.name })
    }
  }
  return options
})
watch(
  peers,
  (list) => {
    for (const opt of list) knownPeers.set(opt.value, opt.label)
  },
  { immediate: true },
)

// The rules read before the workspace's, with whose they are.
const ahead = computed(() => [
  ...(network.value?.platform ?? []).map((rule) => ({ ...rule, by: 'platform' })),
  ...(network.value?.worker ?? []).map((rule) => ({ ...rule, by: 'worker' })),
])
const reached = computed(() => ahead.value.filter((rule) => rule.direction === 'ingress'))
const reaching = computed(() => ahead.value.filter((rule) => rule.direction === 'egress'))
const enforced = computed(() => network.value?.network_policies?.state === 'enforced')

const save = useAction(
  ({ rules }: { rules: Schemas['AllowIn'][]; kind: 'add' | 'remove' }) =>
    props.owner.kind === 'workspace'
      ? unwrap(
          api.PUT('/v1/workspaces/{workspace_id}/network', {
            params: { path: { workspace_id: props.owner.id } },
            body: { rules },
          }),
        )
      : unwrap(
          api.PUT('/v1/clusters/{cluster_id}/network', {
            params: { path: { cluster_id: props.owner.id } },
            body: { rules },
          }),
        ),
  {
    invalidate: ['workspaces', 'clusters'],
    success: ({ kind }) =>
      t(kind === 'remove' ? 'modules.network.ruleRemoved' : 'modules.network.ruleSaved'),
  },
)
const own = computed<Schemas['AllowIn'][]>(() =>
  (network.value?.rules ?? []).map(({ protocol, ports, peer, note }) => ({
    protocol,
    ports,
    peer,
    note,
  })),
)
const adding = reactive<Omit<Schemas['AllowIn'], 'note'>>({
  peer: 'team',
  protocol: 'tcp',
  ports: '',
})
function add() {
  save.mutate(
    { rules: [...own.value, { ...adding, note: '' }], kind: 'add' },
    {
      onSuccess: () => Object.assign(adding, { peer: 'team', protocol: 'tcp', ports: '' }),
    },
  )
}
const remove = (index: number) =>
  save.mutate({ rules: own.value.filter((_, i) => i !== index), kind: 'remove' })
</script>

<template>
  <section :class="['space-y-2.5', card && 'border-border bg-card rounded-xl border p-5']">
    <h3 class="font-semibold">{{ t('modules.network.title') }}</h3>
    <div v-if="networkPending && !network" class="space-y-2" aria-busy="true">
      <Skeleton class="h-4 w-48" />
      <Skeleton class="h-9 w-full" />
    </div>
    <div v-else-if="networkError" class="flex flex-wrap items-center gap-3 text-sm">
      <p class="text-destructive flex-1">{{ errorText(networkError) }}</p>
      <Button variant="outline" size="sm" @click="refetchNetwork()">{{ t('common.retry') }}</Button>
    </div>
    <template v-else-if="network">
      <p v-if="!network.isolation" class="text-muted-foreground text-xs" role="note">
        {{ t('modules.network.notIsolated') }}
      </p>
      <template v-else>
        <p
          v-if="!enforced"
          class="bg-warning/10 text-warning flex items-start gap-2 rounded-lg p-3 text-xs"
          role="note"
        >
          <TriangleAlert class="mt-px size-3.5 shrink-0" aria-hidden="true" />
          {{
            network.network_policies?.state === 'unenforced'
              ? t('modules.network.unenforced')
              : t('modules.network.unchecked')
          }}
        </p>
        <p class="text-muted-foreground text-xs">{{ t('modules.network.reachedBy') }}</p>
        <ul class="space-y-1.5">
          <li v-for="(rule, i) in reached" :key="`ahead-${i}`" class="flex items-center gap-2">
            <Badge :variant="rule.action === 'allow' ? 'soft' : 'danger'">
              {{ t(`modules.network.action.${rule.action}`) }}
            </Badge>
            <span class="flex-1">
              {{ t(`modules.network.from.${rule.peer}`) }} · {{ traffic(t, rule) }}
            </span>
            <span class="text-muted-foreground text-xs">{{
              t(`modules.network.by.${rule.by}`)
            }}</span>
          </li>
          <li v-for="(rule, i) in network.rules" :key="`own-${i}`" class="flex items-center gap-2">
            <Badge variant="soft">{{ t('modules.network.action.allow') }}</Badge>
            <span class="flex-1">
              {{ rule.peer === 'team' ? t('modules.network.from.team') : rule.peer_name }}
              · {{ traffic(t, rule) }}
            </span>
            <IconButton
              v-if="!locked"
              :label="t('modules.network.remove')"
              :disabled="save.isPending.value"
              @click="remove(i)"
            >
              <X />
            </IconButton>
          </li>
          <li v-if="!reached.length && !network.rules.length" class="text-muted-foreground">
            {{ t('modules.network.isolated') }}
          </li>
        </ul>
        <form v-if="!locked" class="flex flex-wrap items-center gap-2" @submit.prevent="add">
          <div class="min-w-36 flex-1">
            <SearchSelect
              v-model="adding.peer"
              :aria-label="t('modules.network.peer')"
              :search-placeholder="t('workspace.search')"
              :pinned="[{ value: 'team', label: t('modules.network.wholeTeam') }]"
              :options="peers"
              :selected-label="knownPeers.get(adding.peer)"
              server-search
              :loading="peersQuery.isFetching.value"
              :has-more="!!peersQuery.hasNextPage.value"
              :error="peersQuery.error.value"
              @search="(q) => (peerSearch = q)"
              @load-more="() => peersQuery.fetchNextPage()"
              @retry="() => peersQuery.refetch()"
            />
          </div>
          <OptionSelect
            v-model="adding.protocol"
            class="w-28"
            :aria-label="t('modules.network.protocol')"
            :options="[
              { value: 'tcp', label: 'TCP' },
              { value: 'udp', label: 'UDP' },
              { value: 'any', label: t('modules.network.anyProtocol') },
            ]"
          />
          <Input
            v-model="adding.ports"
            class="w-32"
            :aria-label="t('modules.network.ports')"
            :placeholder="t('modules.network.everyPort')"
            pattern="\d{1,5}(-\d{1,5})?"
          />
          <Button variant="outline" type="submit" :loading="save.isPending.value"
            ><Plus />{{ t('modules.network.allow') }}</Button
          >
        </form>
        <template v-if="reaching.length">
          <p class="text-muted-foreground text-xs">{{ t('modules.network.reaching') }}</p>
          <ul class="space-y-1.5">
            <li v-for="(rule, i) in reaching" :key="`egress-${i}`" class="flex items-center gap-2">
              <Badge :variant="rule.action === 'allow' ? 'soft' : 'danger'">
                {{ t(`modules.network.action.${rule.action}`) }}
              </Badge>
              <span class="flex-1 font-mono text-xs">{{ rule.peer }}</span>
              <span class="text-muted-foreground text-xs">{{ traffic(t, rule) }}</span>
              <span class="text-muted-foreground text-xs">{{
                t(`modules.network.by.${rule.by}`)
              }}</span>
            </li>
          </ul>
        </template>
      </template>
    </template>
  </section>
</template>
