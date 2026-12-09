<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { refDebounced } from '@vueuse/core'
import { Check, Mail } from 'lucide-vue-next'
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery, metaQuery } from '@/api/query'
import FormDialog from '@/components/common/FormDialog.vue'
import FormField from '@/components/common/FormField.vue'
import OptionSelect from '@/components/common/OptionSelect.vue'
import Avatar from '@/components/profile/Avatar.vue'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { useAction } from '@/composables/action'
import { useMe } from '@/composables/me'

// Inviting someone to a team: an account found by its name or whole email
// address, or an address that is sent a link. Those who manage every team
// may add an account at once instead.
const open = defineModel<boolean>('open', { required: true })
const props = defineProps<{ teamId: string; roles: { value: string; label: string }[] }>()

const { t } = useI18n()
const { can } = useMe()
const { data: meta } = useQuery(metaQuery)
// Only while invitations go out by email does an address get one.
const byEmail = computed(() => !!meta.value?.team.invite_by_email)
const form = reactive({ q: '', role: 'member', direct: false })
const chosen = ref<Schemas['Candidate']>()
const typed = refDebounced(
  computed(() => form.q.trim()),
  250,
)
watch(open, (value) => {
  if (value) Object.assign(form, { q: '', role: 'member', direct: false })
  chosen.value = undefined
})

const { data: candidates, isFetching } = useQuery({
  ...apiQuery('/v1/teams/{team_id}/candidates', () => ({
    params: { path: { team_id: props.teamId }, query: { q: typed.value } },
  })),
  enabled: () => open.value && typed.value.length > 0,
})
// An address nobody was found by gets a link.
const address = computed(() =>
  byEmail.value &&
  !chosen.value &&
  !candidates.value?.length &&
  /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(typed.value)
    ? typed.value
    : '',
)

const invite = useAction(
  async () => {
    const role = form.role as Schemas['InvitationCreate']['role']
    if (chosen.value && form.direct)
      return unwrap(
        api.POST('/v1/teams/{team_id}/members', {
          params: { path: { team_id: props.teamId } },
          body: { username: chosen.value.username, role },
        }),
      )
    return unwrap(
      api.POST('/v1/teams/{team_id}/invitations', {
        params: { path: { team_id: props.teamId } },
        body: chosen.value ? { user_id: chosen.value.id, role } : { email: address.value, role },
      }),
    )
  },
  {
    invalidate: ['teams'],
    success: () =>
      form.direct
        ? t('team.memberAdded', { name: chosen.value?.username })
        : t('team.invite.sent', { name: chosen.value?.username ?? address.value }),
    done: () => (open.value = false),
  },
)
</script>

<template>
  <FormDialog
    v-model:open="open"
    :title="t('team.invite.title')"
    :description="t('team.invite.hint')"
    :action="form.direct ? t('team.add') : t('team.invite.send')"
    :loading="invite.isPending.value"
    :disabled="!chosen && !address"
    @submit="(chosen || address) && invite.mutate()"
  >
    <FormField
      :label="t('team.invite.who')"
      :hint="
        typed && candidates?.length && !chosen
          ? t('team.invite.pickHint')
          : !typed
            ? t(byEmail ? 'team.invite.startHint' : 'team.invite.startHintNoEmail')
            : undefined
      "
    >
      <Input
        v-model="form.q"
        autocomplete="off"
        :placeholder="t('team.invite.search')"
        @update:model-value="chosen = undefined"
      />
    </FormField>
    <ul
      v-if="typed && candidates?.length"
      class="border-border max-h-56 overflow-y-auto rounded-md border"
      :aria-label="t('team.invite.found')"
    >
      <li v-for="person in candidates" :key="person.id">
        <button
          type="button"
          class="hover:bg-accent flex w-full items-center gap-3 px-3 py-2 text-left"
          :aria-pressed="chosen?.id === person.id"
          @click="chosen = person"
        >
          <Avatar :name="person.username" :url="person.avatar_url" />
          <span class="min-w-0 flex-1">
            <span class="block truncate font-medium">{{
              person.display_name || person.username
            }}</span>
            <span class="text-muted-foreground block truncate text-xs">{{ person.username }}</span>
          </span>
          <Check v-if="chosen?.id === person.id" class="text-primary size-4" aria-hidden="true" />
        </button>
      </li>
    </ul>
    <p v-else-if="address" class="bg-muted flex items-center gap-2 rounded-md px-3 py-2 text-sm">
      <Mail class="size-4 shrink-0" aria-hidden="true" />{{ t('team.invite.byLink', { address }) }}
    </p>
    <p v-else-if="typed && !isFetching" class="text-muted-foreground text-sm">
      {{ t(byEmail ? 'team.invite.none' : 'team.invite.noneNoEmail') }}
    </p>
    <FormField :label="t('team.roleLabel')">
      <OptionSelect v-model="form.role" :options="roles" />
    </FormField>
    <label v-if="chosen && can('team:manage')" class="flex items-center gap-2 text-sm">
      <Checkbox v-model="form.direct" />{{ t('team.invite.direct') }}
    </label>
  </FormDialog>
</template>
