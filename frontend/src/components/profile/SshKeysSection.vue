<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { Check, Copy, KeyRound, Plus, Trash2 } from 'lucide-vue-next'
import { reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import FormDialog from '@/components/common/FormDialog.vue'
import FormField from '@/components/common/FormField.vue'
import IconButton from '@/components/common/IconButton.vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { Textarea } from '@/components/ui/textarea'
import { useAction } from '@/composables/action'
import { useClipboardFeedback } from '@/composables/clipboard'
import { confirm } from '@/composables/confirm'
import { reauthenticated } from '@/composables/reauth'
import { errorText } from '@/i18n/errors'
import { dateTime } from '@/lib/format'

type Key = Schemas['SSHKey']

const { t, locale } = useI18n()
const section = ref<HTMLElement | null>(null)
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

const { copiedKey, announcement, copy } = useClipboardFeedback<string>()

function copyField(tag: string, value: string) {
  void copy(value, { key: tag, container: section.value })
}
</script>

<template>
  <section ref="section" class="border-border bg-card space-y-3 rounded-xl border p-5">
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
    <div v-if="keys.isPending.value && !keys.data.value" class="space-y-2" aria-busy="true">
      <Skeleton v-for="n in 2" :key="n" class="h-12 w-full rounded-md" />
    </div>
    <div v-else-if="keys.error.value" class="flex flex-wrap items-center gap-3 text-sm">
      <p class="text-destructive flex-1">{{ errorText(keys.error.value) }}</p>
      <Button variant="outline" size="sm" @click="keys.refetch()">{{ t('common.retry') }}</Button>
    </div>
    <p v-else-if="!keys.data.value?.length" class="text-muted-foreground">
      {{ t('profile.noKeys') }}
    </p>
    <ul v-else class="space-y-2">
      <li
        v-for="key in keys.data.value"
        :key="key.id"
        class="bg-muted flex items-center gap-3 rounded-md px-3 py-2"
      >
        <KeyRound class="text-muted-foreground size-4 shrink-0" aria-hidden="true" />
        <div class="min-w-0 flex-1">
          <p class="truncate font-medium">{{ key.name }}</p>
          <p class="text-muted-foreground flex items-center gap-1 font-mono text-xs">
            <span class="truncate">{{ key.fingerprint }}</span>
            <IconButton
              class="size-5 shrink-0"
              :label="
                copiedKey === `fp:${key.id}` ? t('common.copied') : t('profile.copyFingerprint')
              "
              @click="copyField(`fp:${key.id}`, key.fingerprint)"
            >
              <Check v-if="copiedKey === `fp:${key.id}`" class="text-primary size-3" />
              <Copy v-else class="size-3" />
            </IconButton>
            <span class="shrink-0 font-sans">· {{ dateTime(key.created_at, locale) }}</span>
          </p>
        </div>
        <IconButton
          v-if="key.public_key"
          :label="copiedKey === `pub:${key.id}` ? t('common.copied') : t('profile.copyPublicKey')"
          @click="copyField(`pub:${key.id}`, key.public_key)"
        >
          <Check v-if="copiedKey === `pub:${key.id}`" class="text-primary" />
          <Copy v-else />
        </IconButton>
        <IconButton :label="t('common.delete')" @click="confirmRemove(key)"><Trash2 /></IconButton>
      </li>
    </ul>
    <span class="sr-only" aria-live="polite">{{ announcement }}</span>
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
