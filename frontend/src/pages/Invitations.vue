<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { CircleAlert, Mail, UsersRound } from 'lucide-vue-next'
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { onSessionReset } from '@/api/auth'
import { ApiError, api, unwrap, type Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import State from '@/components/common/State.vue'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { useAction } from '@/composables/action'
import { useTeam } from '@/composables/team'
import { toast } from '@/composables/toast'
import { errorText } from '@/i18n/errors'
import { relativeTime } from '@/lib/format'

type Invited = Schemas['Invited']
interface Entry {
  invitation: Invited
  viaLink: boolean
  inAccount: boolean
}

const STORAGE_KEY = 'idekube.invitation.token'

function readStoredToken(): string {
  try {
    return sessionStorage.getItem(STORAGE_KEY) ?? ''
  } catch {
    return ''
  }
}
function writeStoredToken(value: string) {
  try {
    if (value) sessionStorage.setItem(STORAGE_KEY, value)
    else sessionStorage.removeItem(STORAGE_KEY)
  } catch {
    // Storage may be unavailable in restricted iframe contexts.
  }
}
function readHashToken(): string {
  const raw = window.location.hash.slice(1)
  if (!raw) return ''
  try {
    return decodeURIComponent(raw)
  } catch {
    return raw
  }
}

// The invitations to join teams: those to the account, and one by a link
// sent to an address, whose token is the fragment of this page's address,
// which no request carries.
const { t, locale } = useI18n()
const router = useRouter()
const { select } = useTeam()
const { data: invitations, error, isPending, refetch } = useQuery(apiQuery('/v1/invitations'))

type LinkState =
  | { status: 'none' }
  | { status: 'loading'; token: string }
  | { status: 'ready'; token: string; invitation: Invited }
  | { status: 'error'; token: string; error: unknown; retryable: boolean }

const linkState = ref<LinkState>({ status: 'none' })
let lookupSeq = 0

function clearLink() {
  lookupSeq++
  linkState.value = { status: 'none' }
  writeStoredToken('')
}

const stopSessionListener = onSessionReset(clearLink)
onBeforeUnmount(() => {
  lookupSeq++
  stopSessionListener()
})

async function lookupLink(tok: string) {
  if (!tok) {
    linkState.value = { status: 'none' }
    return
  }
  const seq = ++lookupSeq
  linkState.value = { status: 'loading', token: tok }
  try {
    const invitation = await unwrap(api.POST('/v1/invitations/find', { body: { token: tok } }))
    if (seq !== lookupSeq) return
    linkState.value = { status: 'ready', token: tok, invitation }
  } catch (failed) {
    if (seq !== lookupSeq) return
    const gone = failed instanceof ApiError && failed.code === 'invitation_gone'
    if (gone) writeStoredToken('')
    linkState.value = { status: 'error', token: gone ? '' : tok, error: failed, retryable: !gone }
  }
}

onMounted(() => {
  const fromHash = readHashToken()
  let tok: string
  if (fromHash) {
    tok = fromHash
    writeStoredToken(fromHash)
    history.replaceState(history.state, '', window.location.pathname + window.location.search)
  } else {
    tok = readStoredToken()
  }
  if (tok) void lookupLink(tok)
})

const linked = computed(() =>
  linkState.value.status === 'ready' ? linkState.value.invitation : undefined,
)
const items = computed<Entry[]>(() => {
  const accountIds = new Set((invitations.value ?? []).map((i) => i.id))
  const list: Entry[] = []
  if (linked.value) {
    list.push({
      invitation: linked.value,
      viaLink: true,
      inAccount: accountIds.has(linked.value.id),
    })
  }
  for (const invitation of invitations.value ?? []) {
    if (linked.value && invitation.id === linked.value.id) continue
    list.push({ invitation, viaLink: false, inAccount: true })
  }
  return list
})

const loading = computed(
  () => linkState.value.status === 'loading' || (isPending.value && !invitations.value),
)

const joined = (entry: Entry) => {
  if (entry.viaLink) clearLink()
  select(entry.invitation.team_id)
  void router.push({ name: 'team', params: { id: entry.invitation.team_id } })
}
const accept = useAction(
  (entry: Entry) =>
    entry.viaLink && !entry.inAccount
      ? unwrap(
          api.POST('/v1/invitations/accept', {
            body: { token: linkState.value.status === 'ready' ? linkState.value.token : '' },
          }),
        )
      : unwrap(
          api.POST('/v1/invitations/{invitation_id}/accept', {
            params: { path: { invitation_id: entry.invitation.id } },
          }),
        ),
  {
    invalidate: ['invitations', 'teams'],
    success: (entry) => t('invitations.joined', { name: entry.invitation.team_name }),
  },
)
const decline = useAction(
  (entry: Entry) =>
    unwrap(
      api.DELETE('/v1/invitations/{invitation_id}', {
        params: { path: { invitation_id: entry.invitation.id } },
      }),
    ),
  {
    invalidate: ['invitations'],
    success: (entry) => t('invitations.declined', { name: entry.invitation.team_name }),
  },
)
function handleDecline(entry: Entry) {
  if (entry.inAccount) {
    decline.mutate(entry, {
      onSuccess: () => {
        if (entry.viaLink) clearLink()
      },
    })
    return
  }
  const name = entry.invitation.team_name
  clearLink()
  toast.success(t('invitations.declined', { name }))
}
</script>

<template>
  <div class="mx-auto max-w-2xl space-y-4">
    <h2 class="text-xl font-semibold">{{ t('invitations.title') }}</h2>
    <div
      v-if="linkState.status === 'error'"
      class="bg-destructive/10 text-destructive flex flex-wrap items-center gap-3 rounded-lg p-3 text-sm"
      role="alert"
    >
      <span class="min-w-0 flex-1">{{ errorText(linkState.error) }}</span>
      <Button
        v-if="linkState.retryable && linkState.token"
        variant="outline"
        size="sm"
        @click="lookupLink(linkState.token)"
      >
        {{ t('common.retry') }}
      </Button>
    </div>
    <div v-if="loading && !items.length" class="space-y-3" aria-busy="true">
      <Skeleton v-for="n in 2" :key="n" class="h-20 w-full rounded-xl" />
    </div>
    <ul v-if="items.length" class="space-y-3">
      <li
        v-for="entry in items"
        :key="entry.invitation.id"
        class="border-border bg-card flex flex-wrap items-center gap-3 rounded-xl border p-4"
      >
        <component
          :is="entry.viaLink ? Mail : UsersRound"
          class="text-muted-foreground size-5 shrink-0"
          aria-hidden="true"
        />
        <div class="min-w-0 flex-1">
          <p class="font-medium">
            {{
              t('invitations.to', {
                team: entry.invitation.team_name,
                role: t(`team.role.${entry.invitation.role}`),
              })
            }}
          </p>
          <p class="text-muted-foreground text-xs">
            {{
              t('invitations.from', {
                inviter: entry.invitation.inviter || '—',
                when: relativeTime(entry.invitation.expires_at, locale),
              })
            }}
          </p>
        </div>
        <Button
          variant="outline"
          size="sm"
          :loading="
            decline.isPending.value &&
            decline.variables.value?.invitation.id === entry.invitation.id
          "
          :disabled="accept.isPending.value || decline.isPending.value"
          @click="handleDecline(entry)"
          >{{ t('invitations.decline') }}</Button
        >
        <Button
          size="sm"
          :loading="
            accept.isPending.value && accept.variables.value?.invitation.id === entry.invitation.id
          "
          :disabled="accept.isPending.value || decline.isPending.value"
          @click="accept.mutate(entry, { onSuccess: () => joined(entry) })"
          >{{ t('invitations.accept') }}</Button
        >
      </li>
    </ul>
    <State
      v-if="error && !items.length"
      :icon="CircleAlert"
      tone="danger"
      :title="t('table.loadFailed')"
      :body="errorText(error)"
    >
      <Button variant="outline" size="sm" @click="refetch()">{{ t('common.retry') }}</Button>
    </State>
    <State
      v-else-if="!loading && !error && !items.length && linkState.status !== 'error'"
      :icon="UsersRound"
      :title="t('invitations.none')"
    />
    <p v-else-if="error" class="text-destructive text-sm">{{ errorText(error) }}</p>
  </div>
</template>
