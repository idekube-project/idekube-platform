<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { Schemas } from '@/api/client'
import { Badge } from '@/components/ui/badge'
import { relativeTime } from '@/lib/format'

defineProps<{ agent: Schemas['AgentOut']; version?: string }>()
const { t, locale } = useI18n()
</script>

<!-- One agent of a worker, in a line, with what needs a look below it. -->
<template>
  <li class="bg-muted space-y-1 rounded-md px-3 py-2">
    <div class="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs">
      <span class="font-mono" :title="agent.instance">{{ agent.instance.slice(0, 8) }}</span>
      <Badge :variant="agent.connected ? 'soft' : 'muted'">
        {{ agent.connected ? t('worker.connected') : t('worker.disconnected') }}
      </Badge>
      <Badge
        v-if="agent.connected && agent.leading"
        variant="soft"
        :title="t('worker.leadingHint')"
      >
        {{ t('worker.leading') }}
      </Badge>
      <Badge v-if="agent.connected && agent.leaving" variant="muted">{{
        t('worker.leaving')
      }}</Badge>
      <span
        class="font-mono"
        :class="
          agent.connected && version && agent.version !== version
            ? 'text-warning'
            : 'text-muted-foreground'
        "
        :title="
          agent.connected && version && agent.version !== version
            ? t('worker.skew', { version: agent.version })
            : undefined
        "
        >{{ agent.version }}</span
      >
      <span v-if="agent.connected && agent.replica" class="text-muted-foreground">
        {{ t('worker.replica', { replica: agent.replica }) }}
      </span>
      <span v-if="agent.connected && agent.synced_at" class="text-muted-foreground">
        · {{ t('worker.synced', { when: relativeTime(agent.synced_at, locale) }) }}
      </span>
      <span v-if="agent.seen_at" class="text-muted-foreground ml-auto">
        {{ relativeTime(agent.seen_at, locale) }}
      </span>
    </div>
    <p v-if="agent.connected && agent.unready" class="text-warning text-xs">
      {{ t('worker.unready', { reason: agent.unready }) }}
    </p>
    <p v-if="agent.maintenance" class="text-warning text-xs">
      {{ t('worker.held', { reason: agent.maintenance }) }}
    </p>
    <p v-if="agent.last_error && !agent.connected" class="text-destructive text-xs">
      {{ t('worker.refused', { error: agent.last_error }) }}
    </p>
  </li>
</template>
