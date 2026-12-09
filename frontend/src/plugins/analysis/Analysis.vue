<script setup lang="ts">
import { keepPreviousData, useQuery } from '@tanstack/vue-query'
import { CircleAlert, Download } from 'lucide-vue-next'
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap } from '@/api/client'
import { apiQuery } from '@/api/query'
import LineChart from '@/components/common/LineChart.vue'
import Segmented from '@/components/common/Segmented.vue'
import State from '@/components/common/State.vue'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { useAction } from '@/composables/action'
import { errorText } from '@/i18n/errors'
import { number } from '@/lib/format'

type Span = '7' | '30' | '90' | '365'
type Measure = 'active_users' | 'running_minutes' | 'logins' | 'starts'
const { t, locale } = useI18n()

const span = ref<Span>('30')
const range = computed(() => {
  const until = new Date()
  const since = new Date(until.getTime() - (Number(span.value) - 1) * 86_400_000)
  const day = (d: Date) => d.toISOString().slice(0, 10)
  return { since: day(since), until: day(until) }
})
const { data, error, isPending, refetch } = useQuery({
  ...apiQuery('/v1/analysis/summary', () => ({ params: { query: range.value } })),
  placeholderData: keepPreviousData,
})

const hours = (minutes: number) => number(minutes / 60, locale.value)
const totals = computed(() => {
  const days = data.value?.days ?? []
  const sum = (key: 'running_minutes' | 'active_minutes' | 'logins') =>
    days.reduce((n, d) => n + d[key], 0)
  return [
    { label: t('modules.analysis.activeUsers'), value: String(data.value?.active_users ?? 0) },
    { label: t('modules.analysis.workspaces'), value: String(data.value?.workspaces ?? 0) },
    { label: t('modules.analysis.runningHours'), value: hours(sum('running_minutes')) },
    { label: t('modules.analysis.activeHours'), value: hours(sum('active_minutes')) },
    { label: t('modules.analysis.logins'), value: String(sum('logins')) },
  ]
})

const measure = ref<Measure>('active_users')
const line = computed(() => [
  {
    name: t(`modules.analysis.measures.${measure.value}`),
    points: (data.value?.days ?? []).map((d) => ({
      at: Date.parse(`${d.day}T12:00:00Z`) / 1000,
      value: measure.value === 'running_minutes' ? d.running_minutes / 60 : d[measure.value],
    })),
  },
])
const format = (v: number) =>
  measure.value === 'running_minutes' ? `${number(v, locale.value)} h` : number(v, locale.value, 0)

const pseudonymous = ref(true)
const exportCSV = useAction(
  async () => {
    const blob = (await unwrap(
      api.GET('/v1/analysis/export', {
        params: { query: { ...range.value, pseudonymous: pseudonymous.value } },
        parseAs: 'blob',
      }),
    )) as Blob
    const link = document.createElement('a')
    link.href = URL.createObjectURL(blob)
    link.download = `usage-${range.value.since}-${range.value.until}.csv`
    link.click()
    URL.revokeObjectURL(link.href)
  },
  { invalidate: [], success: () => t('modules.analysis.exported') },
)
</script>

<template>
  <div class="space-y-4">
    <header class="flex flex-wrap items-center gap-3">
      <p class="text-muted-foreground min-w-0 flex-1">{{ t('modules.analysis.hint') }}</p>
      <Segmented
        v-model="span"
        :label="t('modules.analysis.span')"
        :options="
          (['7', '30', '90', '365'] as const).map((value) => ({
            value,
            label: t('modules.analysis.days', { n: Number(value) }),
          }))
        "
      />
    </header>

    <State
      v-if="error && !data"
      :icon="CircleAlert"
      tone="danger"
      :title="t('table.loadFailed')"
      :body="errorText(error)"
    >
      <Button variant="outline" size="sm" @click="refetch()">{{ t('common.retry') }}</Button>
    </State>

    <div v-else-if="isPending && !data" class="space-y-4" aria-busy="true">
      <div class="grid grid-cols-2 gap-4 md:grid-cols-5">
        <Skeleton v-for="n in 5" :key="n" class="h-20 rounded-xl" />
      </div>
      <Skeleton class="h-72 rounded-xl" />
      <div class="grid gap-4 xl:grid-cols-2">
        <Skeleton class="h-48 rounded-xl" />
        <Skeleton class="h-48 rounded-xl" />
      </div>
    </div>

    <template v-else-if="data">
      <div
        v-if="error"
        role="alert"
        class="border-destructive/30 bg-destructive/10 text-destructive flex flex-wrap items-center gap-3 rounded-xl border px-4 py-3 text-sm"
      >
        <CircleAlert class="size-4 shrink-0" aria-hidden="true" />
        <span class="min-w-0 flex-1">{{ errorText(error) }}</span>
        <Button variant="outline" size="sm" @click="refetch()">{{ t('common.retry') }}</Button>
      </div>

      <dl class="grid grid-cols-2 gap-4 md:grid-cols-5">
        <div
          v-for="tile in totals"
          :key="tile.label"
          class="border-border bg-card rounded-xl border p-4"
        >
          <dt class="text-muted-foreground text-xs">{{ tile.label }}</dt>
          <dd class="mt-1 text-2xl font-semibold tabular-nums">{{ tile.value }}</dd>
        </div>
      </dl>

      <section class="border-border bg-card space-y-4 rounded-xl border p-5">
        <header class="flex flex-wrap items-center gap-3">
          <h2 class="min-w-0 flex-1 text-base font-semibold">
            {{ t('modules.analysis.dayByDay') }}
          </h2>
          <Segmented
            v-model="measure"
            :label="t('modules.analysis.measure')"
            :options="
              (['active_users', 'running_minutes', 'logins', 'starts'] as const).map((value) => ({
                value,
                label: t(`modules.analysis.measures.${value}`),
              }))
            "
          />
        </header>
        <LineChart :lines="line" :label="line[0]!.name" :format />
      </section>

      <div class="grid gap-4 xl:grid-cols-2">
        <section
          v-for="by in ['templates', 'teams'] as const"
          :key="by"
          class="border-border bg-card min-w-0 space-y-3 rounded-xl border p-5"
        >
          <h2 class="text-base font-semibold">{{ t(`modules.analysis.by.${by}`) }}</h2>
          <p v-if="!data[by].length" class="text-muted-foreground">
            {{ t('modules.analysis.nothing') }}
          </p>
          <div v-else class="overflow-x-auto">
            <table class="w-full text-sm">
              <thead class="text-muted-foreground text-xs">
                <tr>
                  <th class="pr-4 pb-1 text-left font-normal">{{ t('common.name') }}</th>
                  <th class="px-2 pb-1 text-right font-normal whitespace-nowrap">
                    {{ t('modules.analysis.runningHours') }}
                  </th>
                  <th class="px-2 pb-1 text-right font-normal whitespace-nowrap">
                    {{ t('modules.analysis.activeHours') }}
                  </th>
                  <th class="pb-1 pl-2 text-right font-normal whitespace-nowrap">
                    {{ t('modules.analysis.people') }}
                  </th>
                </tr>
              </thead>
              <tbody class="divide-border divide-y">
                <tr v-for="row in data[by]" :key="row.id ?? 'gone'">
                  <td class="py-2 pr-4">{{ row.name || t('modules.analysis.deleted') }}</td>
                  <td class="px-2 py-2 text-right whitespace-nowrap tabular-nums">
                    {{ hours(row.running_minutes) }}
                  </td>
                  <td class="px-2 py-2 text-right whitespace-nowrap tabular-nums">
                    {{ hours(row.active_minutes) }}
                  </td>
                  <td class="py-2 pl-2 text-right whitespace-nowrap tabular-nums">
                    {{ row.users }}
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </section>
      </div>

      <section
        class="border-border bg-card flex flex-wrap items-center gap-4 rounded-xl border p-5"
      >
        <div class="min-w-0 flex-1">
          <h2 class="text-base font-semibold">{{ t('modules.analysis.export') }}</h2>
          <p class="text-muted-foreground">{{ t('modules.analysis.exportHint') }}</p>
        </div>
        <label class="flex items-center gap-2 text-[13px]">
          <Switch v-model="pseudonymous" />{{ t('modules.analysis.pseudonymous') }}
        </label>
        <Button variant="outline" :loading="exportCSV.isPending.value" @click="exportCSV.mutate()">
          <Download />{{ t('modules.analysis.download') }}
        </Button>
      </section>
    </template>
  </div>
</template>
