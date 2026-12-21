<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { Eye, EyeOff, GraduationCap, Link2, Pencil, Trash2 } from 'lucide-vue-next'
import { computed, ref, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap, type Schemas } from '@/api/client'
import { apiQuery } from '@/api/query'
import CopyBlock from '@/components/CopyBlock.vue'
import DataTable from '@/components/common/DataTable.vue'
import FormDialog from '@/components/common/FormDialog.vue'
import FormField from '@/components/common/FormField.vue'
import IconButton from '@/components/common/IconButton.vue'
import Modal from '@/components/common/Modal.vue'
import State from '@/components/common/State.vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useMe } from '@/composables/me'
import { dateTime } from '@/lib/format'

type Platform = Schemas['PlatformOut']

const SECRET_MASK = '**********'

const { t, locale } = useI18n()
const { can } = useMe()
const page = ref(1)
const { data, error, refetch } = useQuery({
  ...apiQuery('/v1/canvas/platforms'),
})
const { data: platformSettings } = useQuery({
  ...apiQuery('/v1/settings'),
  enabled: () => can('settings:read'),
  select: (all) => ({
    external:
      (all.find((s) => s.name === 'platform')?.value as { external_url?: string } | undefined)
        ?.external_url ?? '',
  }),
})
const externalOrigin = computed(() =>
  (platformSettings.value?.external || window.location.origin).replace(/\/+$/, ''),
)
const callback = computed(() => `${externalOrigin.value}/v1/canvas/oauth/callback`)
const externalUnset = computed(
  () =>
    can('settings:read') &&
    platformSettings.value !== undefined &&
    !platformSettings.value.external,
)

const columns = computed(() => [
  { key: 'title', label: t('modules.canvas.platform') },
  { key: 'files', label: t('modules.canvas.files'), class: 'hidden md:table-cell' },
  { key: 'created', label: t('modules.canvas.registered'), class: 'hidden lg:table-cell' },
])

const link = useAction(() => unwrap(api.POST('/v1/canvas/registrations')), { invalidate: [] })
type RegistrationOut = NonNullable<typeof link.data.value>
type PlatformModal =
  | { kind: 'none' }
  | { kind: 'register'; registration: RegistrationOut }
  | {
      kind: 'edit'
      id: string
      title: string
      api_client_id: string
      api_client_secret: string
      secretShown: boolean
    }

const modal = ref<PlatformModal>({ kind: 'none' })
function closeModal() {
  modal.value = { kind: 'none' }
}

function makeLink() {
  link.mutate(undefined, {
    onSuccess: (registration) => {
      modal.value = { kind: 'register', registration }
    },
  })
}

const secretInputId = useId()
function edit(p: Platform) {
  modal.value = {
    kind: 'edit',
    id: p.id,
    title: p.title,
    api_client_id: p.api_client_id,
    api_client_secret: p.api_client_id ? SECRET_MASK : '',
    secretShown: false,
  }
}
const save = useAction(
  (payload: { id: string; title: string; api_client_id: string; api_client_secret: string }) =>
    unwrap(
      api.PUT('/v1/canvas/platforms/{platform_id}', {
        params: { path: { platform_id: payload.id } },
        body: {
          title: payload.title,
          api_client_id: payload.api_client_id,
          api_client_secret: payload.api_client_secret,
        },
      }),
    ),
  {
    invalidate: ['canvas'],
    success: () => t('modules.canvas.saved'),
    done: closeModal,
  },
)
function submitEdit() {
  if (modal.value.kind !== 'edit') return
  save.mutate({
    id: modal.value.id,
    title: modal.value.title,
    api_client_id: modal.value.api_client_id,
    api_client_secret: modal.value.api_client_secret,
  })
}
const remove = useAction(
  (p: Platform) =>
    unwrap(
      api.DELETE('/v1/canvas/platforms/{platform_id}', { params: { path: { platform_id: p.id } } }),
    ),
  { invalidate: ['canvas'], success: ({ title }) => t('modules.canvas.removed', { title }) },
)
async function confirmRemove(p: Platform) {
  if (
    await confirm({
      title: t('modules.canvas.removeTitle', { title: p.title }),
      body: t('modules.canvas.removeBody'),
      action: t('common.delete'),
    })
  )
    remove.mutate(p)
}
</script>

<template>
  <div class="space-y-4">
    <section class="border-border bg-card space-y-2 rounded-xl border p-5">
      <h2 class="text-base font-semibold">{{ t('modules.canvas.callbackTitle') }}</h2>
      <p class="text-muted-foreground">{{ t('modules.canvas.callbackHint') }}</p>
      <CopyBlock :text="callback" inline />
      <p v-if="externalUnset" class="text-warning flex flex-wrap items-center gap-x-2 text-xs">
        <span>{{ t('modules.canvas.externalUnset') }}</span>
        <RouterLink
          :to="{ name: 'settings', query: { section: 'platform' } }"
          class="underline underline-offset-4"
        >
          {{ t('modules.canvas.configureExternalURL') }}
        </RouterLink>
      </p>
    </section>

    <DataTable
      v-model:page="page"
      :columns
      :rows="data"
      :row-key="(p) => p.id"
      :row-label="(p) => p.title"
      :total="data?.length ?? 0"
      :page-size="50"
      :error
      @retry="refetch()"
    >
      <template #toolbar>
        <Button class="ml-auto" :loading="link.isPending.value" @click="makeLink">
          <Link2 />{{ t('modules.canvas.register') }}
        </Button>
      </template>
      <template #cell-title="{ row }">
        <p class="font-medium">{{ row.title }}</p>
        <p class="text-muted-foreground font-mono text-xs">
          {{ row.base_url }} · {{ row.client_id }}
        </p>
      </template>
      <template #cell-files="{ row }">
        {{ row.api_client_id ? t('modules.canvas.filesOn') : t('modules.canvas.filesOff') }}
      </template>
      <template #cell-created="{ row }">
        <span class="text-muted-foreground">{{ dateTime(row.created_at, locale) }}</span>
      </template>
      <template #actions="{ row }">
        <IconButton :label="t('common.edit')" @click="edit(row)"><Pencil /></IconButton>
        <IconButton :label="t('common.delete')" @click="confirmRemove(row)"><Trash2 /></IconButton>
      </template>
      <template #empty>
        <State
          :icon="GraduationCap"
          :title="t('modules.canvas.none')"
          :body="t('modules.canvas.noneBody')"
        >
          <Button :loading="link.isPending.value" @click="makeLink">
            <Link2 />{{ t('modules.canvas.register') }}
          </Button>
        </State>
      </template>
    </DataTable>
  </div>

  <Modal
    :open="modal.kind === 'register'"
    :title="t('modules.canvas.register')"
    :persistent="true"
    @update:open="(open: boolean) => !open && closeModal()"
  >
    <div v-if="modal.kind === 'register'" class="space-y-4">
      <p class="text-muted-foreground">{{ t('modules.canvas.registerHint') }}</p>
      <CopyBlock :text="modal.registration.url" inline />
      <p class="text-muted-foreground text-xs">{{ t('modules.canvas.byHand') }}</p>
      <div class="space-y-2">
        <div class="space-y-1">
          <p class="text-muted-foreground text-xs">{{ t('modules.canvas.loginURL') }}</p>
          <CopyBlock :text="modal.registration.login" inline />
        </div>
        <div class="space-y-1">
          <p class="text-muted-foreground text-xs">{{ t('modules.canvas.launchURL') }}</p>
          <CopyBlock :text="modal.registration.launch" inline />
        </div>
        <div class="space-y-1">
          <p class="text-muted-foreground text-xs">{{ t('modules.canvas.jwksURL') }}</p>
          <CopyBlock :text="modal.registration.jwks" inline />
        </div>
      </div>
      <footer class="flex justify-end">
        <Button @click="closeModal">{{ t('common.close') }}</Button>
      </footer>
    </div>
  </Modal>

  <FormDialog
    :open="modal.kind === 'edit'"
    :title="t('modules.canvas.edit')"
    :action="t('common.save')"
    :loading="save.isPending.value"
    @update:open="(open: boolean) => !open && closeModal()"
    @submit="submitEdit"
  >
    <template v-if="modal.kind === 'edit'">
      <FormField :label="t('modules.canvas.platform')">
        <Input v-model="modal.title" required maxlength="128" />
      </FormField>
      <FormField
        :label="t('modules.canvas.apiClientID')"
        :hint="t('modules.canvas.apiHint', { console: externalOrigin })"
      >
        <Input v-model="modal.api_client_id" maxlength="255" autocomplete="off" />
      </FormField>
      <FormField :label="t('modules.canvas.callbackTitle')">
        <CopyBlock :text="callback" inline />
        <p v-if="externalUnset" class="text-warning flex flex-wrap items-center gap-x-2 text-xs">
          <span>{{ t('modules.canvas.externalUnset') }}</span>
          <RouterLink
            :to="{ name: 'settings', query: { section: 'platform' } }"
            class="underline underline-offset-4"
          >
            {{ t('modules.canvas.configureExternalURL') }}
          </RouterLink>
        </p>
      </FormField>
      <FormField
        :for="secretInputId"
        :label="t('modules.canvas.apiClientSecret')"
        :hint="
          modal.api_client_secret === SECRET_MASK ? t('modules.canvas.secretKeepHint') : undefined
        "
      >
        <div class="relative">
          <Input
            :id="secretInputId"
            v-model="modal.api_client_secret"
            :type="modal.secretShown ? 'text' : 'password'"
            autocomplete="off"
            class="pr-9"
          />
          <IconButton
            class="absolute top-1/2 right-1 -translate-y-1/2"
            :label="modal.secretShown ? t('common.hide') : t('common.show')"
            @click="modal.secretShown = !modal.secretShown"
          >
            <EyeOff v-if="modal.secretShown" /><Eye v-else />
          </IconButton>
        </div>
      </FormField>
    </template>
  </FormDialog>
</template>
