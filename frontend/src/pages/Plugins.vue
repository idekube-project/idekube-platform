<script setup lang="ts">
import { useQuery, useQueryClient } from '@tanstack/vue-query'
import { CircleAlert, Puzzle, Settings2 } from 'lucide-vue-next'
import type { Component } from 'vue'
import { useI18n } from 'vue-i18n'
import type { RouteLocationRaw } from 'vue-router'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import State from '@/components/common/State.vue'
import { Switch } from '@/components/ui/switch'
import { useAction } from '@/composables/action'
import { useMe } from '@/composables/me'
import { errorText } from '@/i18n/errors'
import { modules } from '@/modules'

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
  te(`modules.${plugin.name}.${key}`) ? t(`modules.${plugin.name}.${key}`) : plugin[key]
const titleOf = (name: string) => {
  const plugin = plugins.value?.find((p) => p.name === name)
  return plugin ? told(plugin, 'title') : name
}

// What the plugin's UI says of itself: the icon of its first page in the
// menu, and where its settings are edited, its own page or the settings
// page's section.
const ui = (name: string) => modules.find((m) => m.plugin && m.name === name)
function iconOf(plugin: Plugin): Component {
  const menu = ui(plugin.name)?.routes?.find((r) => r.meta?.menu)?.meta?.menu
  return (menu?.icon as Component | undefined) ?? Puzzle
}
function settingsOf(plugin: Plugin): RouteLocationRaw | undefined {
  const page = ui(plugin.name)?.settings?.page
  if (page) return { name: page }
  const section = plugin.settings[0]
  return section ? { name: 'settings', query: { section } } : undefined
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
      class="border-border bg-card flex flex-col gap-4 rounded-xl border p-5 shadow-xs"
    >
      <header class="flex items-start gap-3">
        <span
          class="bg-primary/10 text-primary flex size-10 shrink-0 items-center justify-center rounded-lg"
          :class="{ 'bg-muted text-muted-foreground': !plugin.enabled }"
        >
          <component :is="iconOf(plugin)" class="size-5" aria-hidden="true" />
        </span>
        <div class="min-w-0 flex-1">
          <h2 class="flex flex-wrap items-center gap-2 text-base font-semibold">
            {{ told(plugin, 'title') }}
            <Badge v-if="plugin.active" variant="soft">{{ t('plugin.on') }}</Badge>
            <Badge v-else-if="plugin.enabled" variant="warning">{{ t('plugin.waiting') }}</Badge>
          </h2>
          <p class="text-muted-foreground mt-1 text-sm">{{ told(plugin, 'description') }}</p>
        </div>
        <Switch
          :model-value="plugin.enabled"
          :disabled="!can('settings:write') || toggle.isPending.value"
          :aria-label="t('plugin.toggle', { name: told(plugin, 'title') })"
          @update:model-value="set(plugin.name, $event)"
        />
      </header>
      <footer
        v-if="plugin.requires.length || (settingsOf(plugin) && can('settings:write'))"
        class="border-border mt-auto flex items-center justify-between gap-3 border-t pt-3"
      >
        <p class="text-muted-foreground text-xs">
          <template v-if="plugin.requires.length">
            {{ t('plugin.requires') }}:
            <span class="text-foreground">{{ plugin.requires.map(titleOf).join(', ') }}</span>
          </template>
        </p>
        <Button
          v-if="settingsOf(plugin) && can('settings:write')"
          as-child
          variant="outline"
          size="sm"
        >
          <RouterLink :to="settingsOf(plugin)!"><Settings2 />{{ t('plugin.settings') }}</RouterLink>
        </Button>
      </footer>
    </li>
  </ul>
</template>
