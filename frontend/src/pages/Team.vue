<script setup lang="ts">
import { keepPreviousData, useQuery } from '@tanstack/vue-query'
import { useEventListener } from '@vueuse/core'
import {
  Clock,
  Coins,
  Gauge,
  HandCoins,
  LogOut,
  Plus,
  Trash2,
  TriangleAlert,
  UserMinus,
  UserRound,
  UsersRound,
} from 'lucide-vue-next'
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { onBeforeRouteLeave, useRoute, useRouter } from 'vue-router'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery, type Resource } from '@/api/query'
import ExpiryPicker from '@/components/billing/ExpiryPicker.vue'
import RequestDialog from '@/components/billing/RequestDialog.vue'
import {
  emptyExpiry,
  expiryPayload,
  useBillingText,
  type ExpiryValue,
} from '@/components/billing/text'
import ResourceFields, { type ResourceValues } from '@/components/ResourceFields.vue'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import DataTable from '@/components/common/DataTable.vue'
import FormField from '@/components/common/FormField.vue'
import FormDialog from '@/components/common/FormDialog.vue'
import IconButton from '@/components/common/IconButton.vue'
import { Input } from '@/components/ui/input'
import SchemaForm from '@/components/settings/SchemaForm.vue'
import { policySchema } from '@/lib/policy'
import { clone } from '@/lib/schemaForm'
import { useSettingsText } from '@/components/settings/text'
import Meter from '@/components/common/Meter.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import State from '@/components/common/State.vue'
import TabPanels from '@/components/common/TabPanels.vue'
import TeamPlan from '@/components/team/TeamPlan.vue'
import InviteDialog from '@/components/team/InviteDialog.vue'
import MemberLimits from '@/components/team/MemberLimits.vue'
import Modal from '@/components/common/Modal.vue'
import QuotaOverrideDialog from '@/components/team/QuotaOverrideDialog.vue'
import TeamIdle from '@/components/team/TeamIdle.vue'
import TeamInvitations from '@/components/team/TeamInvitations.vue'
import UsageMeters from '@/components/UsageMeters.vue'
import { useAccelerators } from '@/composables/accelerators'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useMe } from '@/composables/me'
import { atLeast, useTeam, useTeamDetail, type TeamRole } from '@/composables/team'
import { usePaging, useQueryParam } from '@/composables/urlState'
import { errorText } from '@/i18n/errors'
import { cores, credits, dateTime, size } from '@/lib/format'

type Member = Schemas['MemberOut']
const ROLES: TeamRole[] = ['owner', 'admin', 'member', 'viewer']

const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const { me, can } = useMe()
const { select } = useTeam()
const { quota: quotaText, teamLimit: teamLimitText } = useBillingText()
const id = route.params.id as string
const tab = useQueryParam('tab')

const { data: team, error } = useTeamDetail(() => id)
const role = computed(() => team.value?.my_role)
const admin = computed(() => atLeast(role.value, 'admin') || can('team:manage'))
const owner = computed(() => atLeast(role.value, 'owner') || can('team:manage'))
const canManageQuota = computed(() => can(['billing:quota', 'team:manage']))
const shared = computed(() => team.value && !team.value.personal)
const title = computed(() =>
  team.value?.personal ? t('team.personalOf', { name: team.value.name }) : team.value?.name,
)

const tabs = computed(() => [
  { value: 'overview', label: t('team.overview') },
  ...(shared.value && (!!role.value || can(['team:read', 'team:manage']))
    ? [{ value: 'members', label: t('team.members') }]
    : []),
  { value: 'quota', label: t('team.quotaTab') },
  { value: 'credits', label: t('team.credits') },
  ...(admin.value && (shared.value || can('team:manage'))
    ? [{ value: 'settings', label: t('team.settings') }]
    : []),
])
const active = computed({
  get: () => {
    const requested = tab.value
    if (requested && tabs.value.some((item) => item.value === requested)) return requested
    return 'overview'
  },
  set: (value) => (tab.value = value),
})

const members = useQuery({
  ...apiQuery('/v1/teams/{team_id}/members', () => ({ params: { path: { team_id: id } } })),
  enabled: () => active.value === 'members',
})
const { page, pageSize, offset } = usePaging(50)
const ledger = useQuery({
  ...apiQuery('/v1/teams/{team_id}/ledger', () => ({
    params: { path: { team_id: id }, query: { limit: pageSize, offset: offset.value } },
  })),
  enabled: () => active.value === 'credits',
  placeholderData: keepPreviousData,
})

const path = { params: { path: { team_id: id } } }
const invalidate: Resource[] = ['teams']

type TeamModal =
  | { kind: 'none' }
  | { kind: 'invite' }
  | { kind: 'override' }
  | { kind: 'ask'; askKind: Schemas['RequestIn']['kind'] }
  | { kind: 'member_limits'; userId: string }
  | { kind: 'grant'; credits: number | null; expiry: ExpiryValue; note: string }

const modal = ref<TeamModal>({ kind: 'none' })
function closeModal() {
  modal.value = { kind: 'none' }
}
function openAsk(kind: Schemas['RequestIn']['kind'] = 'credits') {
  modal.value = { kind: 'ask', askKind: kind }
}
function openGrant() {
  modal.value = { kind: 'grant', credits: null, expiry: emptyExpiry(), note: '' }
}

watch(
  [() => route.query.ask, admin],
  ([val, isAdmin]) => {
    if (!isAdmin) return
    if (val === 'credits' || val === 'quota' || val === 'plan') {
      openAsk(val)
      const query = { ...route.query }
      delete query.ask
      router.replace({ query })
    }
  },
  { immediate: true },
)

const isOverResourceQuota = computed(() => {
  const usage = team.value?.usage
  if (!usage) return false
  const { used, quota: lim } = usage
  if (
    used.workspaces > lim.workspaces ||
    used.cpu_m > lim.cpu_m ||
    used.memory_mb > lim.memory_mb ||
    used.storage_mb > lim.storage_mb ||
    used.gpu > lim.gpu
  )
    return true
  for (const [tier, limit] of Object.entries(lim.accelerators ?? {})) {
    if ((used.accelerators?.[tier] ?? 0) > limit) return true
  }
  return false
})

// What a member made, against what they may: their own limits or the team's.
const limited = (member: Member) => member.role === 'member' || member.role === 'viewer'
const limitsOf = (member: Member) =>
  limited(member) ? (member.quota ?? team.value?.member_quota) : null
function share(member: Member) {
  const limits = limitsOf(member)
  if (!limits) return t('team.noLimit')
  const parts = (['workspaces', 'cpu_m', 'memory_mb', 'storage_mb', 'gpu'] as const)
    .filter((key) => limits[key] != null)
    .map((key) => {
      const used = member.used[key] ?? 0
      const shown = (v: number) =>
        key === 'cpu_m'
          ? cores(v, locale.value)
          : key.endsWith('_mb')
            ? size(v, locale.value)
            : String(v)
      return `${t(`resources.${key}`)} ${shown(used)} / ${shown(limits[key]!)}`
    })
  return parts.join(' · ')
}
const limiting = computed(() => {
  const current = modal.value
  return current.kind === 'member_limits'
    ? members.data.value?.find((m) => m.user_id === current.userId)
    : undefined
})
const setLimits = useAction(
  ({ member, limits }: { member: Member; limits: Schemas['Limits'] | null }) =>
    unwrap(
      api.PUT('/v1/teams/{team_id}/members/{user_id}/quota', {
        params: { path: { team_id: id, user_id: member.user_id } },
        body: { quota: limits },
      }),
    ),
  {
    invalidate,
    success: ({ member }) => t('team.memberQuota.saved', { name: member.username }),
    done: closeModal,
  },
)
const assignable = computed(() =>
  ROLES.filter((value) => can('team:manage') || atLeast(role.value, value)).map((value) => ({
    value,
    label: t(`team.role.${value}`),
  })),
)
const canManageMember = (member: Member) =>
  admin.value && member.user_id !== me.value?.id && (owner.value || member.role !== 'owner')
const memberPath = (member: Member) => ({
  params: { path: { team_id: id, user_id: member.user_id } },
})
const changeRole = useAction(
  ({ member, role }: { member: Member; role: TeamRole }) =>
    unwrap(
      api.PATCH('/v1/teams/{team_id}/members/{user_id}', { ...memberPath(member), body: { role } }),
    ),
  { invalidate, success: ({ member }) => t('team.roleChanged', { name: member.username }) },
)
const removeMember = useAction(
  (member: Member) =>
    unwrap(api.DELETE('/v1/teams/{team_id}/members/{user_id}', memberPath(member))),
  {
    invalidate,
    success: (member) =>
      member.user_id === me.value?.id
        ? t('team.left', { name: team.value?.name })
        : t('team.memberRemoved', { name: member.username }),
    done: () => {
      if (!atLeast(role.value, 'viewer')) router.push({ name: 'workspaces' })
    },
  },
)
async function confirmRemove(member: Member) {
  const self = member.user_id === me.value?.id
  const confirmed = await confirm({
    title: self
      ? t('team.leaveTitle', { name: team.value?.name })
      : t('team.removeTitle', { name: member.username }),
    body: t(self ? 'team.leaveBody' : 'team.removeBody'),
    action: t(self ? 'team.leave' : 'team.remove'),
  })
  if (!confirmed) return
  await removeMember.mutateAsync(member)
  if (self) router.push({ name: 'workspaces' })
}

const isClawback = computed(() => modal.value.kind === 'grant' && (modal.value.credits ?? 0) < 0)
const grantAmountInvalid = computed(
  () =>
    modal.value.kind !== 'grant' ||
    modal.value.credits == null ||
    !Number.isFinite(modal.value.credits) ||
    modal.value.credits === 0,
)
const grantAmountError = computed(() =>
  modal.value.kind === 'grant' && modal.value.credits === 0 ? t('team.grantZeroError') : undefined,
)
const grant = useAction(
  ({ credits: amount, expiry, note }: { credits: number; expiry: ExpiryValue; note: string }) =>
    unwrap(
      api.POST('/v1/teams/{team_id}/credits', {
        ...path,
        body: {
          credits: amount,
          note: note.trim(),
          ...(amount >= 0 ? expiryPayload(expiry) : {}),
        },
      }),
    ),
  {
    invalidate,
    success: ({ credits: amount }) => t(amount < 0 ? 'team.clawedBack' : 'team.granted'),
    done: closeModal,
  },
)
function submitGrant() {
  if (modal.value.kind !== 'grant' || grantAmountInvalid.value || !modal.value.note.trim()) return
  grant.mutate({
    credits: modal.value.credits!,
    expiry: modal.value.expiry,
    note: modal.value.note,
  })
}

const revokeOverride = useAction(
  () => unwrap(api.DELETE('/v1/teams/{team_id}/quota-override', path)),
  { invalidate, success: () => t('team.quotaOverride.revoked') },
)
async function confirmRevokeOverride() {
  const confirmed = await confirm({
    title: t('team.quotaOverride.revokeTitle'),
    body: t('team.quotaOverride.revokeBody'),
    action: t('team.quotaOverride.revoke'),
  })
  if (confirmed) revokeOverride.mutate()
}

const settings = reactive({ name: '', description: '' })
const quota = ref<ResourceValues>({})
const maxOwnedTeams = ref<number | null>(null)
// Devices per class, within gpu; a class without a number is limited by gpu alone.
const tierLimits = ref<Record<string, number | null>>({})
const policy = ref<Record<string, unknown>>({})
// A team's credit policy reads as the billing settings' do.
const policyText = useSettingsText().fieldText(() => 'billing')

const settingsSnapshot = () =>
  JSON.stringify({ name: settings.name, description: settings.description })
const quotaSnapshot = () => JSON.stringify({ quota: quota.value, tierLimits: tierLimits.value })
const maxTeamsSnapshot = () => JSON.stringify(maxOwnedTeams.value)
const policySnapshot = () => JSON.stringify(policy.value)

const settingsBase = ref('')
const quotaBase = ref('')
const maxTeamsBase = ref('')
const policyBase = ref('')
const loadedTeamId = ref('')

const settingsDirty = computed(
  () => !!settingsBase.value && settingsSnapshot() !== settingsBase.value,
)
const quotaDirty = computed(() => !!quotaBase.value && quotaSnapshot() !== quotaBase.value)
const maxTeamsDirty = computed(
  () => !!maxTeamsBase.value && maxTeamsSnapshot() !== maxTeamsBase.value,
)
const policyDirty = computed(() => !!policyBase.value && policySnapshot() !== policyBase.value)
const anyDirty = computed(
  () => settingsDirty.value || quotaDirty.value || maxTeamsDirty.value || policyDirty.value,
)

function syncSettings(value: Schemas['TeamDetail']) {
  Object.assign(settings, { name: value.name, description: value.description })
  settingsBase.value = settingsSnapshot()
}
function syncQuota(value: Schemas['TeamDetail']) {
  quota.value = { ...value.baseline_quota }
  tierLimits.value = { ...value.baseline_quota.accelerators }
  quotaBase.value = quotaSnapshot()
}
function syncMaxTeams(value: Schemas['TeamDetail']) {
  const custom = value.team_limit?.custom
  const limit = value.team_limit?.limit
  if (custom != null) maxOwnedTeams.value = custom
  else if (limit != null && value.team_limit?.source !== 'override') maxOwnedTeams.value = limit
  else maxOwnedTeams.value = custom ?? limit ?? null
  maxTeamsBase.value = maxTeamsSnapshot()
}
function syncPolicy(value: Schemas['TeamDetail']) {
  policy.value = clone(value.credit.policy)
  policyBase.value = policySnapshot()
}

// Keep unsaved inline edits intact across background refetches; sync only
// clean forms or when switching to a different team.
watch(
  team,
  (value) => {
    if (!value) return
    const switched = value.id !== loadedTeamId.value
    if (switched || !settingsDirty.value) syncSettings(value)
    if (switched || !quotaDirty.value) syncQuota(value)
    if (switched || !maxTeamsDirty.value) syncMaxTeams(value)
    if (switched || !policyDirty.value) syncPolicy(value)
    loadedTeamId.value = value.id
  },
  { immediate: true },
)

onBeforeRouteLeave(
  () =>
    !anyDirty.value ||
    confirm({
      title: t('form.discardTitle'),
      body: t('form.discardBody'),
      action: t('form.discard'),
    }),
)
useEventListener(window, 'beforeunload', (event) => anyDirty.value && event.preventDefault())

type TeamFormSection = 'settings' | 'quota' | 'max_teams' | 'policy' | 'member_quota'
const savingSection = ref<TeamFormSection | null>(null)
const update = useAction(
  ({ body }: { section: TeamFormSection; body: Schemas['TeamUpdate'] }) =>
    unwrap(api.PATCH('/v1/teams/{team_id}', { ...path, body })),
  {
    invalidate,
    success: () => t('team.saved'),
    done: () => (savingSection.value = null),
    onError: () => (savingSection.value = null),
  },
)
const isSaving = (section: TeamFormSection) =>
  update.isPending.value && savingSection.value === section

async function saveAndSync(
  section: TeamFormSection,
  body: Schemas['TeamUpdate'],
  sync: (value: Schemas['TeamDetail']) => void,
) {
  savingSection.value = section
  try {
    await update.mutateAsync({ section, body })
    if (team.value) sync(team.value)
  } catch {
    // Error toast is already surfaced by useAction.
  }
}
const remove = useAction(() => unwrap(api.DELETE('/v1/teams/{team_id}', path)), {
  invalidate,
  success: () => t('team.deleted', { name: team.value?.name }),
  done: () => {
    select('')
    router.push({ name: 'workspaces' })
  },
})
async function confirmDelete() {
  const confirmed = await confirm({
    title: t('team.deleteTitle', { name: team.value?.name }),
    body: t('team.deleteBody'),
    action: t('team.delete'),
  })
  if (confirmed) remove.mutate()
}

const memberColumns = computed(() => [
  { key: 'user', label: t('team.member') },
  { key: 'role', label: t('team.roleLabel') },
  { key: 'share', label: t('team.memberQuota.share'), class: 'hidden lg:table-cell' },
  { key: 'since', label: t('team.since'), class: 'hidden md:table-cell' },
])
const ledgerColumns = computed(() => [
  { key: 'at', label: t('audit.time') },
  { key: 'kind', label: t('team.entry') },
  { key: 'credits', label: t('team.amount') },
  { key: 'validity', label: t('billing.validityLabel'), class: 'hidden sm:table-cell' },
  { key: 'note', label: t('team.note'), class: 'hidden md:table-cell' },
])
function expiryStatus(entry: Schemas['LedgerEntry']): 'active' | 'used' | 'expired' | null {
  if (!entry.expires_at) return null
  if (Date.parse(entry.expires_at) <= Date.now()) return 'expired'
  if ((entry.remaining ?? 0) <= 0) return 'used'
  return 'active'
}
const { classes: tiers, title: tierTitle } = useAccelerators()
function saveQuota() {
  const accelerators = Object.fromEntries(
    Object.entries(tierLimits.value).filter((entry): entry is [string, number] =>
      Number.isFinite(entry[1]),
    ),
  )
  void saveAndSync(
    'quota',
    { quota: { ...quota.value, accelerators } as Schemas['Quota'] },
    syncQuota,
  )
}
const dimension = (key: string) =>
  key.startsWith('gpu:') ? tierTitle(key.slice(4)) : t(`resources.${key}`)
const breakdown = (detail: Record<string, number>) =>
  Object.entries(detail)
    .map(([key, value]) => `${dimension(key)} ${credits(value, locale.value)}`)
    .join(' · ')
</script>

<template>
  <State
    v-if="error"
    :icon="UsersRound"
    tone="danger"
    :title="t('table.loadFailed')"
    :body="errorText(error)"
  />
  <template v-else-if="team">
    <header class="flex flex-wrap items-center gap-3">
      <span
        class="bg-muted text-muted-foreground flex size-10 items-center justify-center rounded-lg"
      >
        <component :is="team.personal ? UserRound : UsersRound" class="size-5" aria-hidden="true" />
      </span>
      <div class="min-w-0 flex-1">
        <h2 class="truncate text-xl font-semibold">{{ title }}</h2>
        <p class="text-muted-foreground">
          <template v-if="role">{{ t(`team.role.${role}`) }} · </template>
          {{ t('team.memberCount', team.members) }}
        </p>
      </div>
      <Button
        v-if="shared && role && role !== 'owner'"
        variant="outline"
        @click="me && confirmRemove({ user_id: me.id, username: me.username } as Member)"
      >
        <LogOut />{{ t('team.leave') }}
      </Button>
    </header>

    <TabPanels v-model="active" :label="t('team.sections')" :tabs>
      <template #overview>
        <div class="grid gap-5 lg:grid-cols-2">
          <section class="border-border bg-card space-y-4 rounded-xl border p-5">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <h3 class="font-semibold">{{ t('usage.title') }}</h3>
              <Badge v-if="team.quota_override" variant="warning">
                {{
                  t('team.quotaOverride.activeBadge', {
                    when: dateTime(team.quota_override.expires_at, locale),
                  })
                }}
              </Badge>
            </div>
            <UsageMeters :usage="team.usage" :team-limit="team.team_limit" />
            <p v-if="isOverResourceQuota" class="text-warning text-xs" role="status">
              {{ t('team.overQuotaHint') }}
            </p>
            <p
              v-if="team.team_limit && team.team_limit.owned > team.team_limit.limit"
              class="text-warning text-xs"
              role="status"
            >
              {{
                t('team.ownedTeamsOverLimit', {
                  owned: team.team_limit.owned,
                  limit: team.team_limit.limit,
                })
              }}
            </p>
          </section>
          <section class="border-border bg-card space-y-4 rounded-xl border p-5">
            <div class="flex items-baseline justify-between gap-4">
              <h3 class="font-semibold">{{ t('team.balance') }}</h3>
              <span
                class="text-2xl font-semibold tabular-nums"
                :class="team.credit.balance <= 0 && 'text-destructive'"
              >
                {{ credits(team.credit.balance, locale) }}
              </span>
            </div>
            <p
              v-if="team.credit.state !== 'ok'"
              class="text-sm"
              :class="team.credit.state === 'low' ? 'text-warning' : 'text-destructive'"
              role="status"
            >
              {{ t(`team.creditState.${team.credit.state}`) }}
            </p>
            <p
              v-if="team.credit.expiring_credits > 0 && team.credit.next_expires_at"
              class="text-muted-foreground text-sm"
            >
              {{
                t('team.expiringSummary', {
                  credits: credits(team.credit.expiring_credits, locale),
                  when: dateTime(team.credit.next_expires_at, locale),
                })
              }}
            </p>
            <Meter
              v-for="limit in team.credit.limits"
              :key="limit.period"
              :label="t(`team.limit.${limit.period}`)"
              :used="limit.spent"
              :limit="limit.credits"
              :text="`${credits(limit.spent, locale)} / ${credits(limit.credits, locale)}`"
            />
            <ul v-if="team.credit.policy.allowances.length" class="text-muted-foreground space-y-1">
              <li v-for="allowance in team.credit.policy.allowances" :key="allowance.period">
                {{
                  t(`team.allowance.${allowance.period}`, {
                    credits: credits(allowance.credits, locale),
                  })
                }}
              </li>
            </ul>
            <ul v-if="team.plan_schedules.length" class="text-muted-foreground space-y-1 text-xs">
              <li v-for="sched in team.plan_schedules" :key="sched.id">
                <span class="text-foreground font-medium"
                  >+{{ credits(sched.credits, locale) }}</span
                >
                · {{ sched.name }} (<code class="font-mono">{{ sched.cron_expr }}</code>
                {{ sched.timezone }})
              </li>
            </ul>
          </section>
        </div>
      </template>

      <template #members>
        <TeamInvitations v-if="admin" :team-id="id" class="mb-4" />
        <DataTable
          :page="1"
          :columns="memberColumns"
          :rows="members.data.value"
          :row-key="(member) => member.user_id"
          :row-label="(member) => member.username"
          :total="members.data.value?.length ?? 0"
          :page-size="1000"
          :error="members.error.value"
          @retry="members.refetch()"
        >
          <template #toolbar>
            <Button v-if="admin" class="ml-auto" @click="modal = { kind: 'invite' }">
              <Plus />{{ t('team.invite.title') }}
            </Button>
          </template>
          <template #cell-user="{ row }">
            <p class="font-medium">{{ row.display_name || row.username }}</p>
            <p class="text-muted-foreground text-xs">
              {{ row.username }}<template v-if="row.email"> · {{ row.email }}</template>
            </p>
          </template>
          <template #cell-role="{ row }">
            <div v-if="canManageMember(row)" class="w-36">
              <OptionSelect
                :model-value="row.role"
                :aria-label="t('team.roleOf', { name: row.username })"
                :options="assignable"
                @update:model-value="
                  (value) => changeRole.mutate({ member: row, role: value as TeamRole })
                "
              />
            </div>
            <Badge v-else :variant="row.role === 'owner' ? 'soft' : 'muted'">{{
              t(`team.role.${row.role}`)
            }}</Badge>
          </template>
          <template #cell-share="{ row }">
            <span class="text-muted-foreground text-xs">{{ share(row) }}</span>
            <Badge v-if="row.quota" variant="muted" class="ml-1">{{
              t('team.memberQuota.own')
            }}</Badge>
          </template>
          <template #cell-since="{ row }">
            <span class="text-muted-foreground">{{ dateTime(row.since, locale) }}</span>
          </template>
          <template v-if="admin" #actions="{ row }">
            <IconButton
              v-if="limited(row)"
              :label="t('team.memberQuota.edit', { name: row.username })"
              @click="modal = { kind: 'member_limits', userId: row.user_id }"
            >
              <Gauge />
            </IconButton>
            <IconButton
              v-if="canManageMember(row)"
              :label="t('team.remove')"
              @click="confirmRemove(row)"
            >
              <UserMinus />
            </IconButton>
          </template>
        </DataTable>
      </template>

      <template #quota>
        <div class="space-y-5">
          <TeamPlan :team :admin @ask="openAsk" />

          <section
            v-if="team.quota_override || can('billing:quota')"
            class="border-border bg-card space-y-3 rounded-xl border p-5"
          >
            <header class="flex flex-wrap items-start justify-between gap-3">
              <div class="space-y-1">
                <h3 class="flex items-center gap-2 font-semibold">
                  {{ t('team.quotaOverride.title') }}
                  <Badge v-if="team.quota_override" variant="warning">
                    {{
                      t('team.expiresAt', {
                        when: dateTime(team.quota_override.expires_at, locale),
                      })
                    }}
                  </Badge>
                </h3>
                <p class="text-muted-foreground text-xs">
                  {{ t('team.quotaOverride.hint') }}
                </p>
              </div>
              <div v-if="can('billing:quota')" class="flex gap-2">
                <Button variant="outline" @click="modal = { kind: 'override' }">
                  <Clock />{{
                    team.quota_override ? t('team.quotaOverride.edit') : t('team.quotaOverride.set')
                  }}
                </Button>
                <Button
                  v-if="team.quota_override"
                  variant="outline"
                  :loading="revokeOverride.isPending.value"
                  @click="confirmRevokeOverride"
                >
                  {{ t('team.quotaOverride.revoke') }}
                </Button>
              </div>
            </header>
            <div v-if="team.quota_override" class="space-y-1 text-sm">
              <p v-if="team.quota_override.quota">
                {{ quotaText(team.quota_override.quota) }}
              </p>
              <p v-if="team.quota_override.max_owned_teams != null">
                {{ teamLimitText(team.quota_override.max_owned_teams) }}
              </p>
              <p v-if="team.quota_override.note" class="text-muted-foreground text-xs">
                {{ team.quota_override.note }}
                <template v-if="team.quota_override.created_by_name">
                  · {{ team.quota_override.created_by_name }}
                </template>
              </p>
            </div>
            <p v-else class="text-muted-foreground text-sm">
              {{ t('team.quotaOverride.none') }}
            </p>
          </section>

          <div v-if="canManageQuota" class="max-w-2xl space-y-5">
            <form
              class="border-border bg-card space-y-4 rounded-xl border p-5"
              @submit.prevent="saveQuota"
            >
              <h3 class="font-semibold">{{ t('team.baselineQuota') }}</h3>
              <p class="text-muted-foreground">
                {{ t(`team.quotaSource.${team.quota_source}`) }}
              </p>
              <ResourceFields
                v-model="quota"
                :keys="['workspaces', 'cpu_m', 'memory_mb', 'storage_mb', 'gpu', 'bandwidth_mbps']"
              />
              <fieldset v-if="tiers.length" class="space-y-3">
                <legend class="text-muted-foreground text-xs font-medium">
                  {{ t('team.tierLimits') }}
                </legend>
                <p class="text-muted-foreground text-xs">{{ t('team.tierLimitsHint') }}</p>
                <div class="grid grid-cols-2 gap-4">
                  <FormField
                    v-for="tier in tiers"
                    :key="tier.name"
                    :label="tier.title || tier.name"
                  >
                    <Input
                      v-model="tierLimits[tier.name]"
                      type="number"
                      min="0"
                      step="1"
                      :placeholder="t('team.unlimited')"
                    />
                  </FormField>
                </div>
              </fieldset>
              <div class="flex gap-2">
                <Button type="submit" :loading="isSaving('quota')">{{ t('common.save') }}</Button>
                <Button
                  v-if="team.custom_quota"
                  type="button"
                  variant="outline"
                  @click="saveAndSync('quota', { quota: null }, syncQuota)"
                  >{{ t('team.useInherited') }}</Button
                >
              </div>
            </form>

            <form
              v-if="team.personal && team.team_limit"
              class="border-border bg-card space-y-4 rounded-xl border p-5"
              @submit.prevent="
                saveAndSync('max_teams', { max_owned_teams: maxOwnedTeams }, syncMaxTeams)
              "
            >
              <div class="space-y-1">
                <h3 class="font-semibold">{{ t('team.ownedTeams') }}</h3>
                <p class="text-muted-foreground">
                  {{ t(`team.ownedTeamsSource.${team.team_limit.source}`) }}
                  ({{ team.team_limit.owned }} / {{ team.team_limit.limit }})
                </p>
              </div>
              <FormField :label="t('billing.maxOwnedTeams')" :hint="t('team.ownedTeamsLowerHint')">
                <Input v-model="maxOwnedTeams" type="number" min="0" step="1" required />
              </FormField>
              <div class="flex gap-2">
                <Button type="submit" :loading="isSaving('max_teams')">{{
                  t('common.save')
                }}</Button>
                <Button
                  v-if="team.team_limit.custom != null"
                  type="button"
                  variant="outline"
                  @click="saveAndSync('max_teams', { max_owned_teams: null }, syncMaxTeams)"
                  >{{ t('team.ownedTeamsUseInherited') }}</Button
                >
              </div>
            </form>
          </div>
        </div>
      </template>

      <template #credits>
        <div class="space-y-5">
          <DataTable
            v-model:page="page"
            :columns="ledgerColumns"
            :rows="ledger.data.value?.items"
            :row-key="(entry) => String(entry.id)"
            :row-label="(entry) => entry.kind"
            :total="ledger.data.value?.total ?? 0"
            :page-size
            :error="ledger.error.value"
            @retry="ledger.refetch()"
          >
            <template #toolbar>
              <div class="space-y-0.5">
                <p class="text-muted-foreground">
                  {{ t('team.balance') }}:
                  <strong class="text-foreground tabular-nums">{{
                    credits(team.credit.balance, locale)
                  }}</strong>
                </p>
                <p
                  v-if="team.credit.expiring_credits > 0 && team.credit.next_expires_at"
                  class="text-muted-foreground text-xs"
                >
                  {{
                    t('team.expiringSummary', {
                      credits: credits(team.credit.expiring_credits, locale),
                      when: dateTime(team.credit.next_expires_at, locale),
                    })
                  }}
                </p>
              </div>
              <div class="ml-auto flex gap-2">
                <Button v-if="admin" variant="outline" @click="openAsk('credits')">
                  <HandCoins />{{ t('team.requestCredits') }}
                </Button>
                <Button v-if="can('billing:credit')" @click="openGrant">
                  <Coins />{{ t('team.grant') }}
                </Button>
              </div>
            </template>
            <template #cell-at="{ row }">
              <span class="text-muted-foreground whitespace-nowrap">{{
                dateTime(row.at, locale)
              }}</span>
            </template>
            <template #cell-kind="{ row }">
              <p class="font-medium">{{ t(`team.kind.${row.kind}`) }}</p>
              <p v-if="row.kind === 'usage'" class="text-muted-foreground text-xs">
                {{ breakdown(row.detail) }}
              </p>
            </template>
            <template #cell-credits="{ row }">
              <span
                class="tabular-nums"
                :class="row.credits < 0 ? 'text-destructive' : 'text-primary'"
              >
                {{ row.credits > 0 ? '+' : '' }}{{ credits(row.credits, locale) }}
              </span>
            </template>
            <template #cell-validity="{ row }">
              <template
                v-if="(row.kind === 'grant' || row.kind === 'allowance') && row.credits > 0"
              >
                <div v-if="row.expires_at" class="space-y-0.5">
                  <Badge :variant="expiryStatus(row) === 'active' ? 'warning' : 'muted'">
                    {{
                      expiryStatus(row) === 'active'
                        ? t('team.expiresAt', { when: dateTime(row.expires_at, locale) })
                        : t(`team.expiryStatus.${expiryStatus(row)}`)
                    }}
                  </Badge>
                  <p
                    v-if="expiryStatus(row) === 'active'"
                    class="text-muted-foreground text-xs tabular-nums"
                  >
                    {{
                      t('team.remaining', {
                        remaining: credits(row.remaining ?? 0, locale),
                        total: credits(row.credits, locale),
                      })
                    }}
                  </p>
                  <p v-else class="text-muted-foreground text-xs">
                    {{ dateTime(row.expires_at, locale) }}
                  </p>
                </div>
                <Badge v-else variant="muted">{{ t('billing.validity.permanent') }}</Badge>
              </template>
              <span v-else class="text-muted-foreground">—</span>
            </template>
            <template #cell-note="{ row }">
              <span class="text-muted-foreground"
                >{{ row.note
                }}<template v-if="row.kind === 'grant'"> · {{ row.actor_name }}</template></span
              >
            </template>
            <template #empty>
              <State :icon="Coins" :title="t('team.noEntries')" />
            </template>
          </DataTable>

          <form
            v-if="canManageQuota"
            class="border-border bg-card max-w-2xl space-y-4 rounded-xl border p-5"
            @submit.prevent="
              saveAndSync('policy', { credit_policy: policy as Schemas['Policy'] }, syncPolicy)
            "
          >
            <h3 class="font-semibold">{{ t('team.policy') }}</h3>
            <p class="text-muted-foreground">{{ t('team.policyHint') }}</p>
            <SchemaForm v-model="policy" :schema="policySchema" def="Policy" :text="policyText" />
            <div class="flex gap-2">
              <Button type="submit" :loading="isSaving('policy')">{{ t('common.save') }}</Button>
              <Button
                v-if="team.credit.custom"
                type="button"
                variant="outline"
                @click="saveAndSync('policy', { credit_policy: null }, syncPolicy)"
                >{{ t('team.useInherited') }}</Button
              >
            </div>
          </form>
        </div>
      </template>

      <template #settings>
        <div class="max-w-2xl space-y-5">
          <form
            v-if="shared"
            class="border-border bg-card space-y-4 rounded-xl border p-5"
            @submit.prevent="
              saveAndSync(
                'settings',
                { name: settings.name, description: settings.description },
                syncSettings,
              )
            "
          >
            <FormField :label="t('common.name')">
              <Input v-model="settings.name" required maxlength="128" />
            </FormField>
            <FormField :label="t('common.description')" :hint="t('form.optional')">
              <Input v-model="settings.description" maxlength="1024" />
            </FormField>
            <Button type="submit" :loading="isSaving('settings')">{{ t('common.save') }}</Button>
          </form>

          <TeamIdle v-if="shared || can('team:manage')" :team-id="id" />

          <section
            v-if="shared"
            class="border-border bg-card space-y-4 rounded-xl border p-5"
            :aria-label="t('team.memberQuota.title')"
          >
            <div class="space-y-1">
              <h3 class="font-semibold">{{ t('team.memberQuota.title') }}</h3>
              <p class="text-muted-foreground">{{ t('team.memberQuota.hint') }}</p>
            </div>
            <MemberLimits
              :limits="team.member_quota"
              :loading="isSaving('member_quota')"
              :reset="t('team.memberQuota.clear')"
              @save="
                (limits) => {
                  savingSection = 'member_quota'
                  update.mutate({ section: 'member_quota', body: { member_quota: limits } })
                }
              "
            />
          </section>

          <section
            v-if="shared && owner"
            class="border-destructive/40 bg-card space-y-3 rounded-xl border p-5"
          >
            <h3 class="text-destructive font-semibold">{{ t('team.delete') }}</h3>
            <p class="text-muted-foreground">{{ t('team.deleteBody') }}</p>
            <Button variant="destructive" @click="confirmDelete"
              ><Trash2 />{{ t('team.delete') }}</Button
            >
          </section>
        </div>
      </template>
    </TabPanels>

    <InviteDialog
      :open="modal.kind === 'invite'"
      :team-id="id"
      :roles="assignable"
      @update:open="(open: boolean) => !open && closeModal()"
    />
    <QuotaOverrideDialog
      v-if="can('billing:quota')"
      :open="modal.kind === 'override'"
      :team="team"
      @update:open="(open: boolean) => !open && closeModal()"
    />
    <RequestDialog
      :open="modal.kind === 'ask'"
      :team-id="team.id"
      :quota="team.usage.quota"
      :team-limit="team.team_limit"
      :initial-kind="modal.kind === 'ask' ? modal.askKind : 'credits'"
      @update:open="(open: boolean) => !open && closeModal()"
    />
    <Modal
      :open="!!limiting"
      :title="t('team.memberQuota.edit', { name: limiting?.username ?? '' })"
      :description="t('team.memberQuota.ownHint')"
      @update:open="(open: boolean) => open || closeModal()"
    >
      <MemberLimits
        v-if="limiting"
        :limits="limiting.quota"
        :loading="setLimits.isPending.value"
        :reset="t('team.memberQuota.useTeam')"
        @save="(limits) => setLimits.mutate({ member: limiting!, limits })"
      />
    </Modal>

    <FormDialog
      :open="modal.kind === 'grant'"
      :title="t(isClawback ? 'team.clawback' : 'team.grant')"
      :description="t('team.grantHint')"
      :action="t(isClawback ? 'team.clawback' : 'team.grant')"
      :loading="grant.isPending.value"
      :disabled="grantAmountInvalid || modal.kind !== 'grant' || !modal.note.trim()"
      @update:open="(open: boolean) => !open && closeModal()"
      @submit="submitGrant"
    >
      <template v-if="modal.kind === 'grant'">
        <FormField
          :label="t('team.amount')"
          :error="grantAmountError"
          :hint="t('team.grantAmountHint')"
        >
          <Input v-model="modal.credits" type="number" step="any" required />
        </FormField>
        <div
          v-if="isClawback"
          role="status"
          class="bg-warning/10 text-warning flex items-start gap-2 rounded-lg p-3 text-xs"
        >
          <TriangleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
          <p>{{ t('team.clawbackNotice') }}</p>
        </div>
        <FormField
          v-if="!isClawback"
          :label="t('billing.validityLabel')"
          :hint="t('billing.validityGrantHint')"
        >
          <ExpiryPicker v-model="modal.expiry" />
        </FormField>
        <FormField :label="t('team.note')">
          <Input v-model="modal.note" required maxlength="512" />
        </FormField>
      </template>
    </FormDialog>
  </template>
</template>
