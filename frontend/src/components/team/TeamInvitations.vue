<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { Mail, UserRound, X } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import IconButton from '@/components/common/IconButton.vue'
import { Badge } from '@/components/ui/badge'
import { useAction } from '@/composables/action'
import { relativeTime } from '@/lib/format'

// The invitations of a team still open, which its admins may withdraw.
const props = defineProps<{ teamId: string }>()
const { t, locale } = useI18n()
const { data: invitations } = useQuery(
  apiQuery('/v1/teams/{team_id}/invitations', () => ({
    params: { path: { team_id: props.teamId } },
  })),
)
const withdraw = useAction(
  (invitation: Schemas['InvitationOut']) =>
    unwrap(
      api.DELETE('/v1/teams/{team_id}/invitations/{invitation_id}', {
        params: { path: { team_id: props.teamId, invitation_id: invitation.id } },
      }),
    ),
  { invalidate: ['teams'], success: () => t('team.invite.withdrawn') },
)
</script>

<template>
  <section v-if="invitations?.length" class="space-y-2">
    <h3 class="text-muted-foreground text-xs font-medium">{{ t('team.invite.pending') }}</h3>
    <ul class="space-y-2">
      <li
        v-for="invitation in invitations"
        :key="invitation.id"
        class="bg-muted flex items-center gap-3 rounded-md px-3 py-2"
      >
        <component
          :is="invitation.email ? Mail : UserRound"
          class="text-muted-foreground size-4 shrink-0"
          aria-hidden="true"
        />
        <span class="min-w-0 flex-1 truncate font-medium">{{
          invitation.username || invitation.email
        }}</span>
        <Badge variant="muted">{{ t(`team.role.${invitation.role}`) }}</Badge>
        <span class="text-muted-foreground hidden text-xs sm:inline">{{
          t('team.invite.expires', { when: relativeTime(invitation.expires_at, locale) })
        }}</span>
        <IconButton :label="t('team.invite.withdraw')" @click="withdraw.mutate(invitation)">
          <X />
        </IconButton>
      </li>
    </ul>
  </section>
</template>
