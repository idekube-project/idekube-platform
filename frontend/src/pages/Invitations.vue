<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { Mail, UsersRound } from 'lucide-vue-next'
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import State from '@/components/common/State.vue'
import { Button } from '@/components/ui/button'
import { useAction } from '@/composables/action'
import { useTeam } from '@/composables/team'
import { errorText } from '@/i18n/errors'
import { relativeTime } from '@/lib/format'

type Invited = Schemas['Invited']

// The invitations to join teams: those to the account, and one by a link
// sent to an address, whose token is the fragment of this page's address,
// which no request carries.
const { t, locale } = useI18n()
const router = useRouter()
const { select } = useTeam()
const { data: invitations, error } = useQuery(apiQuery('/v1/invitations'))

const token = ref('')
const linked = ref<Invited>()
const linkError = ref<unknown>()
onMounted(async () => {
  token.value = decodeURIComponent(window.location.hash.slice(1))
  if (!token.value) return
  history.replaceState(history.state, '', window.location.pathname)
  try {
    linked.value = await unwrap(api.POST('/v1/invitations/find', { body: { token: token.value } }))
  } catch (failed) {
    linkError.value = failed
  }
})

const joined = (team: Invited) => {
  select(team.team_id)
  router.push({ name: 'team', params: { id: team.team_id } })
}
const accept = useAction(
  (invitation: Invited) =>
    invitation === linked.value
      ? unwrap(api.POST('/v1/invitations/accept', { body: { token: token.value } }))
      : unwrap(
          api.POST('/v1/invitations/{invitation_id}/accept', {
            params: { path: { invitation_id: invitation.id } },
          }),
        ),
  {
    invalidate: ['invitations', 'teams'],
    success: (invitation) => t('invitations.joined', { name: invitation.team_name }),
  },
)
const decline = useAction(
  (invitation: Invited) =>
    unwrap(
      api.DELETE('/v1/invitations/{invitation_id}', {
        params: { path: { invitation_id: invitation.id } },
      }),
    ),
  {
    invalidate: ['invitations'],
    success: (invitation) => t('invitations.declined', { name: invitation.team_name }),
  },
)
</script>

<template>
  <div class="mx-auto max-w-2xl space-y-4">
    <h2 class="text-xl font-semibold">{{ t('invitations.title') }}</h2>
    <p v-if="linkError" class="bg-destructive/10 text-destructive rounded-lg p-3" role="alert">
      {{ errorText(linkError) }}
    </p>
    <ul class="space-y-3">
      <li
        v-for="invitation in [...(linked ? [linked] : []), ...(invitations ?? [])]"
        :key="invitation.id"
        class="border-border bg-card flex flex-wrap items-center gap-3 rounded-xl border p-4"
      >
        <component
          :is="invitation === linked ? Mail : UsersRound"
          class="text-muted-foreground size-5 shrink-0"
          aria-hidden="true"
        />
        <div class="min-w-0 flex-1">
          <p class="font-medium">
            {{
              t('invitations.to', {
                team: invitation.team_name,
                role: t(`team.role.${invitation.role}`),
              })
            }}
          </p>
          <p class="text-muted-foreground text-xs">
            {{
              t('invitations.from', {
                inviter: invitation.inviter || '—',
                when: relativeTime(invitation.expires_at, locale),
              })
            }}
          </p>
        </div>
        <Button
          v-if="invitation !== linked"
          variant="outline"
          size="sm"
          :disabled="decline.isPending.value"
          @click="decline.mutate(invitation)"
          >{{ t('invitations.decline') }}</Button
        >
        <Button
          size="sm"
          :loading="accept.isPending.value"
          @click="accept.mutate(invitation, { onSuccess: () => joined(invitation) })"
          >{{ t('invitations.accept') }}</Button
        >
      </li>
    </ul>
    <State
      v-if="!linked && invitations && !invitations.length"
      :icon="UsersRound"
      :title="t('invitations.none')"
    />
    <p v-if="error" class="text-destructive">{{ errorText(error) }}</p>
  </div>
</template>
