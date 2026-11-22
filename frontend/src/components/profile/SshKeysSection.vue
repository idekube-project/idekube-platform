<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { KeyRound, Plus, Trash2 } from 'lucide-vue-next'
import { reactive } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import { Button } from '@/components/ui/button'
import FormField from '@/components/common/FormField.vue'
import FormDialog from '@/components/common/FormDialog.vue'
import IconButton from '@/components/common/IconButton.vue'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { useAction } from '@/composables/action'
import { reauthenticated } from '@/composables/reauth'
import { confirm } from '@/composables/confirm'
import { dateTime } from '@/lib/format'

type Key = Schemas['SSHKey']

const { t, locale } = useI18n()
const keys = useQuery({
  ...apiQuery('/v1/users/me/ssh-keys'),
})
const form = reactive({ open: false, name: '', public_key: '' })
const add = useAction(
  () =>
    reauthenticated(() =>
      unwrap(
        api.POST('/v1/users/me/ssh-keys', {
          body: { name: form.name, public_key: form.public_key },
        }),
      ),
    ),
  {
    invalidate: ['users'],
    success: () => t('profile.keyAdded'),
    done: () => (form.open = false),
  },
)
const remove = useAction(
  (key: Key) =>
    unwrap(api.DELETE('/v1/users/me/ssh-keys/{key_id}', { params: { path: { key_id: key.id } } })),
  { invalidate: ['users'], success: ({ name }) => t('profile.keyDeleted', { name }) },
)
async function confirmRemove(key: Key) {
  if (
    await confirm({
      title: t('profile.deleteKeyTitle', { name: key.name }),
      body: t('profile.deleteKeyBody'),
      action: t('common.delete'),
    })
  )
    remove.mutate(key)
}
</script>

<template>
  <section class="border-border bg-card space-y-3 rounded-xl border p-5">
    <header class="flex flex-wrap items-center gap-3">
      <div class="flex-1">
        <h2 class="text-base font-semibold">{{ t('profile.sshKeys') }}</h2>
        <p class="text-muted-foreground">{{ t('profile.sshKeysHint') }}</p>
      </div>
      <Button
        variant="outline"
        size="sm"
        @click="Object.assign(form, { open: true, name: '', public_key: '' })"
        ><Plus />{{ t('profile.addKey') }}</Button
      >
    </header>
    <p v-if="!keys.data.value?.length" class="text-muted-foreground">{{ t('profile.noKeys') }}</p>
    <ul class="space-y-2">
      <li
        v-for="key in keys.data.value"
        :key="key.id"
        class="bg-muted flex items-center gap-3 rounded-md px-3 py-2"
      >
        <KeyRound class="text-muted-foreground size-4 shrink-0" aria-hidden="true" />
        <div class="min-w-0 flex-1">
          <p class="truncate font-medium">{{ key.name }}</p>
          <p class="text-muted-foreground truncate font-mono text-xs">
            {{ key.fingerprint }} · {{ dateTime(key.created_at, locale) }}
          </p>
        </div>
        <IconButton :label="t('common.delete')" @click="confirmRemove(key)"><Trash2 /></IconButton>
      </li>
    </ul>
  </section>

  <FormDialog
    v-model:open="form.open"
    :title="t('profile.addKey')"
    :action="t('profile.addKey')"
    :loading="add.isPending.value"
    @submit="add.mutate()"
  >
    <FormField :label="t('common.name')" :hint="t('profile.keyNameHint')"
      ><Input v-model="form.name" maxlength="128"
    /></FormField>
    <FormField :label="t('profile.publicKey')" :hint="t('profile.publicKeyHint')">
      <Textarea
        v-model="form.public_key"
        required
        rows="4"
        spellcheck="false"
        class="font-mono text-xs"
        placeholder="ssh-ed25519 AAAA… you@laptop"
      />
    </FormField>
  </FormDialog>
</template>
