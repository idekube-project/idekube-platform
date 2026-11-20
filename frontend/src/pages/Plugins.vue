<script setup lang="ts">
import { useQuery, useQueryClient } from '@tanstack/vue-query'
import { CircleAlert, Puzzle } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import { Badge } from '@/components/ui/badge'
import State from '@/components/common/State.vue'
import { Switch } from '@/components/ui/switch'
import { useAction } from '@/composables/action'
import { useMe } from '@/composables/me'
import { errorText } from '@/i18n/errors'

type Plugin = Schemas['PluginOut']

const { t, te } = useI18n()
const { can } = useMe()

const queryClient = useQueryClient()
const { data: plugins, error } = useQuery({
  ...apiQuery('/v1/plugins'),
})

// A plugin's own messages name it in the reader's language; the backend's
// description is the fallback.
const told = (plugin: Plugin, key: 'title' | 'description') =>
  te(`plugins.${plugin.name}.${key}`) ? t(`plugins.${plugin.name}.${key}`) : plugin[key]
const titleOf = (name: string) => {
  const plugin = plugins.value?.find((p) => p.name === name)
  return plugin ? told(plugin, 'title') : name
}

const toggle = useAction(
  ({ name, enabled }: { name: string; enabled: boolean }) =>
    unwrap(api.PUT('/v1/plugins/{name}', { params: { path: { name } }, body: { enabled } })),
  {
    invalidate: ['plugins', 'meta', 'settings'],
    success: ({ name, enabled }) =>
      t(enabled ? 'plugin.turnedOn' : 'plugin.turnedOff', { name: titleOf(name) }),
  },
)
// The switch shows the choice at once; a refused one is undone when the
// plugins are read again.
function set(name: string, enabled: boolean) {
  queryClient.setQueryData(apiQuery('/v1/plugins').queryKey, (list) =>
    list?.map((p) =>
      p.name === name
        ? {
            ...p,
            enabled,
            active: enabled && p.requires.every((r) => list.find((q) => q.name === r)?.active),
          }
        : p,
    ),
  )
  toggle.mutate({ name, enabled })
}
</script>

<template>
  <State
    v-if="error"
    :icon="CircleAlert"
    tone="danger"
    :title="t('table.loadFailed')"
    :body="errorText(error)"
  />
  <State
    v-else-if="plugins && !plugins.length"
    :icon="Puzzle"
    :title="t('plugin.noneTitle')"
    :body="t('plugin.noneBody')"
  />
  <ul v-else class="grid gap-4 lg:grid-cols-2">
    <li
      v-for="plugin in plugins"
      :key="plugin.name"
      class="border-border bg-card flex flex-col gap-3 rounded-xl border p-5"
    >
      <header class="flex items-start justify-between gap-4">
        <div class="min-w-0">
          <h2 class="flex items-center gap-2 text-base font-semibold">
            {{ told(plugin, 'title') }}
            <Badge v-if="plugin.active" variant="soft">{{ t('plugin.on') }}</Badge>
            <Badge v-else-if="plugin.enabled" variant="warning">{{ t('plugin.waiting') }}</Badge>
          </h2>
          <p class="text-muted-foreground mt-1">{{ told(plugin, 'description') }}</p>
        </div>
        <Switch
          :model-value="plugin.enabled"
          :disabled="!can('settings:write') || toggle.isPending.value"
          :aria-label="t('plugin.toggle', { name: told(plugin, 'title') })"
          @update:model-value="set(plugin.name, $event)"
        />
      </header>
      <dl class="text-muted-foreground grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-xs">
        <template v-if="plugin.requires.length">
          <dt>{{ t('plugin.requires') }}</dt>
          <dd class="text-foreground">{{ plugin.requires.map(titleOf).join(', ') }}</dd>
        </template>
        <template v-if="plugin.settings.length">
          <dt>{{ t('nav.settings') }}</dt>
          <dd class="flex flex-wrap gap-x-3">
            <RouterLink
              v-for="section in plugin.settings"
              :key="section"
              :to="{ name: 'settings', query: { section } }"
              class="text-primary hover:underline"
            >
              {{ te(`settings.sections.${section}`) ? t(`settings.sections.${section}`) : section }}
            </RouterLink>
          </dd>
        </template>
      </dl>
    </li>
  </ul>
</template>
