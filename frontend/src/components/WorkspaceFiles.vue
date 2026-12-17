<script setup lang="ts">
import { queriesOf } from '@/api/query'
import { useQuery, useQueryClient } from '@tanstack/vue-query'
import {
  ArrowUp,
  ChevronRight,
  Download,
  File,
  Folder,
  FolderPlus,
  HardDrive,
  Trash2,
  Upload,
} from 'lucide-vue-next'
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ApiError } from '@/api/client'
import { call, download, sidecar, filesQuery } from '@/api/sidecar'
import type { components } from '@/api/sidecar.d'
import { Button } from '@/components/ui/button'
import FormField from '@/components/common/FormField.vue'
import FormDialog from '@/components/common/FormDialog.vue'
import QueryFailure from '@/components/common/QueryFailure.vue'
import IconButton from '@/components/common/IconButton.vue'
import { Input } from '@/components/ui/input'
import { confirm } from '@/composables/confirm'
import { useAction } from '@/composables/action'
import { toast } from '@/composables/toast'
import { diagnosticText } from '@/i18n/errors'
import { bytes, relativeTime } from '@/lib/format'

type Entry = components['schemas']['Entry']

const props = defineProps<{ workspace: string }>()
const { t, locale } = useI18n()
const queryClient = useQueryClient()
const path = ref('')
watch(
  () => props.workspace,
  () => (path.value = ''),
)

const listing = useQuery({ ...filesQuery(() => props.workspace, path), retry: 1 })
const refresh = () => queryClient.invalidateQueries(queriesOf('sidecar'))

// The volume the folder is in, then each folder below it.
const crumbs = computed(() => {
  const here = listing.data.value
  const out = [{ label: t('files.volumes'), path: '' }]
  if (!here || here.path === '/') return out
  const top = queryClient.getQueryData(filesQuery(props.workspace, '').queryKey)
  const mount = top?.entries
    .filter((e) => here.path === e.path || here.path.startsWith(`${e.path}/`))
    .sort((a, b) => b.path.length - a.path.length)[0]
  if (!mount) return [...out, { label: here.path, path: here.path }]
  out.push({ label: mount.path, path: mount.path })
  let at = mount.path
  for (const part of here.path.slice(mount.path.length).split('/').filter(Boolean)) {
    at = `${at}/${part}`
    out.push({ label: part, path: at })
  }
  return out
})

async function act(run: () => Promise<unknown>, done: string) {
  try {
    await run()
    toast.success(done)
  } catch (error) {
    toast.error(diagnosticText(error))
  } finally {
    await refresh()
  }
}

const folder = reactive({ open: false, name: '' })
const createFolder = useAction(
  async (name: string) => {
    const { client } = await sidecar(props.workspace)
    await call(
      client.POST('/.idekube/api/folders', {
        params: { query: { path: `${path.value}/${name}` } },
      }),
    )
    return name
  },
  {
    invalidate: ['sidecar'],
    success: (name) => t('files.folderCreated', { name }),
    done: () => {
      folder.open = false
      folder.name = ''
    },
  },
)

async function remove(entry: Entry) {
  const ok = await confirm({
    title: t('files.deleteTitle', { name: entry.name }),
    body: t(entry.dir ? 'files.deleteFolderBody' : 'files.deleteFileBody'),
    action: t('common.delete'),
  })
  if (!ok) return
  await act(
    async () => {
      const { client } = await sidecar(props.workspace)
      await call(client.DELETE('/.idekube/api/files', { params: { query: { path: entry.path } } }))
    },
    t('files.deleted', { name: entry.name }),
  )
}

const picker = ref<HTMLInputElement>()
const uploading = ref(0)
async function upload(files: FileList | null) {
  for (const file of Array.from(files ?? [])) {
    const target = `${path.value}/${file.name}`
    uploading.value++
    await act(
      async () => {
        const side = await sidecar(props.workspace)
        try {
          await side.upload(target, file, false)
        } catch (error) {
          const exists = error instanceof ApiError && error.status === 409
          if (
            !exists ||
            !(await confirm({
              title: t('files.replaceTitle', { name: file.name }),
              body: t('files.replaceBody'),
              action: t('files.replace'),
            }))
          )
            throw error
          await side.upload(target, file, true)
        }
      },
      t('files.uploaded', { name: file.name }),
    ).finally(() => uploading.value--)
  }
  if (picker.value) picker.value.value = ''
}

const get = (entry: Entry) =>
  download(props.workspace, entry.path).catch((error) => toast.error(diagnosticText(error)))
</script>

<template>
  <section class="space-y-2.5">
    <header class="flex flex-wrap items-center gap-2">
      <h3 class="flex-1 font-semibold">{{ t('files.title') }}</h3>
      <template v-if="path && listing.data.value && !listing.error.value">
        <Button
          variant="outline"
          size="sm"
          @click="Object.assign(folder, { open: true, name: '' })"
        >
          <FolderPlus />{{ t('files.newFolder') }}
        </Button>
        <Button variant="outline" size="sm" :loading="uploading > 0" @click="picker?.click()">
          <Upload />{{ t('files.upload') }}
        </Button>
        <input
          ref="picker"
          type="file"
          multiple
          hidden
          @change="upload(($event.target as HTMLInputElement).files)"
        />
      </template>
    </header>
    <nav
      class="text-muted-foreground flex flex-wrap items-center gap-1 font-mono text-xs"
      :aria-label="t('files.title')"
    >
      <template v-for="(crumb, i) in crumbs" :key="crumb.path">
        <ChevronRight v-if="i" class="size-3" aria-hidden="true" />
        <button type="button" class="hover:text-foreground rounded px-1" @click="path = crumb.path">
          {{ crumb.label }}
        </button>
      </template>
    </nav>
    <QueryFailure
      v-if="listing.error.value"
      :title="t('files.unavailable')"
      :error="listing.error.value"
      @retry="listing.refetch()"
    />
    <p v-else-if="listing.isPending.value" role="status">{{ t('common.loading') }}</p>
    <ul v-else class="border-border divide-border divide-y rounded-lg border">
      <li v-if="path">
        <button
          type="button"
          class="hover:bg-accent flex w-full items-center gap-2.5 px-3 py-2 text-left"
          @click="
            path = listing.data.value?.parent === '/' ? '' : (listing.data.value?.parent ?? '')
          "
        >
          <ArrowUp class="text-muted-foreground size-4" aria-hidden="true" />..
        </button>
      </li>
      <li
        v-for="entry in listing.data.value?.entries"
        :key="entry.path"
        class="flex items-center gap-1 pr-1"
      >
        <button
          type="button"
          class="hover:bg-accent flex min-w-0 flex-1 items-center gap-2.5 px-3 py-2 text-left"
          :disabled="!entry.dir || !!entry.error"
          @click="path = entry.path"
        >
          <HardDrive
            v-if="!path"
            class="text-muted-foreground size-4 shrink-0"
            aria-hidden="true"
          />
          <Folder v-else-if="entry.dir" class="text-primary size-4 shrink-0" aria-hidden="true" />
          <File v-else class="text-muted-foreground size-4 shrink-0" aria-hidden="true" />
          <span class="min-w-0 flex-1 truncate" :class="!path && 'font-mono text-xs'">{{
            entry.name
          }}</span>
          <span v-if="!entry.dir" class="text-muted-foreground shrink-0 text-xs tabular-nums">{{
            bytes(entry.size, locale)
          }}</span>
          <span v-if="entry.error" class="text-destructive text-xs break-words">{{
            entry.error
          }}</span>
          <span v-else class="text-muted-foreground hidden shrink-0 text-xs sm:inline">{{
            relativeTime(entry.modified, locale)
          }}</span>
        </button>
        <Button v-if="entry.error" variant="outline" size="sm" @click="listing.refetch()">{{
          t('common.retry')
        }}</Button>
        <IconButton
          v-else
          :label="entry.dir ? t('files.downloadFolder') : t('files.download')"
          @click="get(entry)"
        >
          <Download />
        </IconButton>
        <IconButton v-if="path" :label="t('common.delete')" @click="remove(entry)"
          ><Trash2
        /></IconButton>
      </li>
      <li
        v-if="listing.data.value && !listing.data.value.entries.length"
        class="text-muted-foreground px-3 py-2"
      >
        {{ t('files.empty') }}
      </li>
    </ul>
  </section>

  <FormDialog
    v-model:open="folder.open"
    :title="t('files.newFolder')"
    :action="t('files.create')"
    :loading="createFolder.isPending.value"
    @submit="createFolder.mutate(folder.name)"
  >
    <FormField :label="t('common.name')">
      <Input v-model="folder.name" required pattern="[^\/]+" maxlength="255" />
    </FormField>
  </FormDialog>
</template>
