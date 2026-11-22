<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { Copy, KeySquare, Plus, Trash2 } from 'lucide-vue-next'
import { reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import { Button } from '@/components/ui/button'
import Modal from '@/components/common/Modal.vue'
import FormField from '@/components/common/FormField.vue'
import FormDialog from '@/components/common/FormDialog.vue'
import IconButton from '@/components/common/IconButton.vue'
import { Input } from '@/components/ui/input'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { reauthenticated } from '@/composables/reauth'
import { toast } from '@/composables/toast'
import { dateTime, relativeTime } from '@/lib/format'

type Token = Schemas['APIToken']

const { t, locale } = useI18n()
const tokens = useQuery({
  ...apiQuery('/v1/users/me/tokens'),
})
const form = reactive({ open: false, name: '', days: 90 as number | null })
const created = ref('')
const create = useAction(
  () =>
    reauthenticated(() =>
      unwrap(
        api.POST('/v1/users/me/tokens', {
          body: { name: form.name, expires_in_days: form.days || null },
        }),
      ),
    ).then((result) => (created.value = result.token)),
  { invalidate: ['users'], done: () => (form.open = false) },
)
const remove = useAction(
  (token: Token) =>
    unwrap(
      api.DELETE('/v1/users/me/tokens/{token_id}', { params: { path: { token_id: token.id } } }),
    ),
  { invalidate: ['users'], success: ({ name }) => t('profile.tokenDeleted', { name }) },
)
async function confirmRemove(token: Token) {
  if (
    await confirm({
      title: t('profile.deleteTokenTitle', { name: token.name }),
      body: t('profile.deleteTokenBody'),
      action: t('common.delete'),
    })
  )
    remove.mutate(token)
}
async function copy() {
  await navigator.clipboard.writeText(created.value)
  toast.success(t('common.copied'))
}
</script>

<template>
  <section class="border-border bg-card space-y-3 rounded-xl border p-5">
    <header class="flex flex-wrap items-center gap-3">
      <div class="flex-1">
        <h2 class="text-base font-semibold">{{ t('profile.tokens') }}</h2>
        <p class="text-muted-foreground">{{ t('profile.tokensHint') }}</p>
      </div>
      <Button
        variant="outline"
        size="sm"
        @click="Object.assign(form, { open: true, name: '', days: 90 })"
        ><Plus />{{ t('profile.newToken') }}</Button
      >
    </header>
    <p v-if="!tokens.data.value?.length" class="text-muted-foreground">
      {{ t('profile.noTokens') }}
    </p>
    <ul class="space-y-2">
      <li
        v-for="token in tokens.data.value"
        :key="token.id"
        class="bg-muted flex items-center gap-3 rounded-md px-3 py-2"
      >
        <KeySquare class="text-muted-foreground size-4 shrink-0" aria-hidden="true" />
        <div class="min-w-0 flex-1">
          <p class="font-medium">
            {{ token.name }} <code class="text-muted-foreground text-xs">{{ token.prefix }}…</code>
          </p>
          <p class="text-muted-foreground text-xs">
            {{
              token.expires_at
                ? t('profile.expires', { when: dateTime(token.expires_at, locale) })
                : t('profile.noExpiry')
            }}
            ·
            {{
              token.last_used_at
                ? t('mfa.used', { when: relativeTime(token.last_used_at, locale) })
                : t('mfa.neverUsed')
            }}
          </p>
        </div>
        <IconButton :label="t('common.delete')" @click="confirmRemove(token)"
          ><Trash2
        /></IconButton>
      </li>
    </ul>
  </section>

  <FormDialog
    v-model:open="form.open"
    :title="t('profile.newToken')"
    :action="t('profile.create')"
    :loading="create.isPending.value"
    @submit="create.mutate()"
  >
    <FormField :label="t('common.name')"
      ><Input
        v-model="form.name"
        required
        maxlength="128"
        :placeholder="t('profile.tokenPlaceholder')"
    /></FormField>
    <FormField :label="t('profile.expiresIn')" :hint="t('profile.expiresHint')">
      <Input v-model="form.days" type="number" min="1" max="3650" :suffix="t('profile.days')" />
    </FormField>
  </FormDialog>

  <Modal
    :open="!!created"
    :title="t('profile.tokenCreated')"
    :description="t('profile.tokenOnce')"
    @update:open="(open) => !open && (created = '')"
  >
    <div class="flex items-center gap-2">
      <code class="bg-muted min-w-0 flex-1 rounded-md p-2 font-mono text-xs break-all select-all">{{
        created
      }}</code>
      <IconButton :label="t('common.copy')" @click="copy"><Copy /></IconButton>
    </div>
    <footer class="mt-4 flex justify-end">
      <Button @click="created = ''">{{ t('common.close') }}</Button>
    </footer>
  </Modal>
</template>
