<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { Crop, ImageUp, RotateCcw } from 'lucide-vue-next'
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap } from '@/api/client'
import { apiQuery } from '@/api/query'
import BrandMark from '@/components/BrandMark.vue'
import FormField from '@/components/common/FormField.vue'
import IconButton from '@/components/common/IconButton.vue'
import ImageCropDialog from '@/components/common/ImageCropDialog.vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useModules } from '@/composables/modules'
import { foreground, lightened, type Brand } from './brand'

type Image = 'logo' | 'favicon' | 'login_background' | 'background'
const IMAGES: Image[] = ['logo', 'favicon', 'login_background', 'background']
// Backdrops are shown as they cover a page; the others whole.
const wide = (name: Image) => name === 'login_background' || name === 'background'
const ACCEPT = 'image/png,image/jpeg,image/gif,image/webp,image/svg+xml,image/x-icon'
const DEFAULT_SITE_NAME = 'IDEKube'
const ICO_TYPES = new Set(['image/x-icon', 'image/vnd.microsoft.icon'])

const { t } = useI18n()
const { told } = useModules()
const brand = computed(() => told<Brand>('branding'))
const broken = reactive<Partial<Record<Image, boolean>>>({})
watch(brand, (next, prev) => {
  for (const name of IMAGES) if (next?.[name] !== prev?.[name]) broken[name] = false
})

// The colours and the site's name, as the settings hold them.
const { data: stored } = useQuery({
  ...apiQuery('/v1/settings'),
  select: (all) => {
    const section = (name: string) => all.find((s) => s.name === name)
    const branding = (section('branding')?.value ?? {}) as { primary: string; primary_dark: string }
    const platform = section('platform')
    return {
      ...branding,
      site_name:
        (platform?.value as { site_name: string } | undefined)?.site_name ?? DEFAULT_SITE_NAME,
      site_name_overridden: platform?.overridden?.includes('site_name') ?? false,
    }
  },
})
const form = reactive({ site_name: '', primary: '', primary_dark: '' })
watch(
  stored,
  (s) =>
    s &&
    Object.assign(form, {
      site_name: s.site_name,
      primary: s.primary,
      primary_dark: s.primary_dark,
    }),
  { immediate: true },
)
const dirty = computed(
  () =>
    !!stored.value &&
    (['site_name', 'primary', 'primary_dark'] as const).some((k) => form[k] !== stored.value![k]),
)
const canResetSiteName = computed(
  () => form.site_name !== DEFAULT_SITE_NAME || !!stored.value?.site_name_overridden,
)
// What a colour picker shows for an empty colour: the one in use.
const shown = (key: 'primary' | 'primary_dark') =>
  form[key] ||
  (key === 'primary_dark' && form.primary ? lightened(form.primary) : '') ||
  (key === 'primary' ? '#26707f' : '#4fb3c4')

const save = useAction(
  async () => {
    const patch = (name: string, body: object) =>
      unwrap(api.PATCH('/v1/settings/{name}', { params: { path: { name } }, body: body as never }))
    await patch('branding', { primary: form.primary, primary_dark: form.primary_dark })
    if (form.site_name !== stored.value?.site_name)
      await patch('platform', { site_name: form.site_name })
  },
  { invalidate: ['settings', 'meta'], success: () => t('modules.branding.saved') },
)

const resetSite = useAction(
  () =>
    unwrap(
      api.PATCH('/v1/settings/{name}', {
        params: { path: { name: 'platform' } },
        body: { site_name: null } as never,
      }),
    ),
  { invalidate: ['settings', 'meta'], success: () => t('modules.branding.siteNameReset') },
)
function resetSiteName() {
  if (stored.value?.site_name_overridden) resetSite.mutate()
  else form.site_name = DEFAULT_SITE_NAME
}

const cropping = ref(false)
const cropFile = ref<File | null>(null)
const removing = ref<Image | null>(null)

const upload = useAction(
  ({ name, file }: { name: Image; file: File }) =>
    unwrap(
      api.PUT('/v1/branding/images/{name}', {
        params: { path: { name } },
        body: file as never,
        bodySerializer: (body) => body as never,
        headers: { 'content-type': file.type || 'image/png' },
      }),
    ),
  {
    invalidate: ['meta'],
    success: () => t('modules.branding.uploaded'),
    done: () => {
      cropping.value = false
      cropFile.value = null
    },
  },
)
const remove = useAction(
  (name: Image) => {
    removing.value = name
    return unwrap(api.DELETE('/v1/branding/images/{name}', { params: { path: { name } } }))
  },
  {
    invalidate: ['meta'],
    success: () => t('modules.branding.removed'),
    done: () => (removing.value = null),
  },
)

function isIco(file: File): boolean {
  return ICO_TYPES.has(file.type) || file.name.toLowerCase().endsWith('.ico')
}

function picked(name: Image, event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  if (name === 'logo' && !isIco(file)) {
    cropFile.value = file
    cropping.value = true
    return
  }
  upload.mutate({ name, file })
}

const loadLogo = useAction(
  async () => {
    const blob = (await unwrap(
      api.GET('/v1/branding/images/{name}', {
        params: { path: { name: 'logo' } },
        parseAs: 'blob',
        cache: 'no-cache',
      }),
    )) as unknown as Blob
    const ext = blob.type === 'image/svg+xml' ? 'svg' : 'png'
    cropFile.value = new File([blob], `logo.${ext}`, { type: blob.type || 'image/png' })
    cropping.value = true
  },
  { invalidate: [] },
)

async function confirmResetImage(name: Image) {
  const confirmed = await confirm({
    title: t('modules.branding.resetImageTitle', { name: t(`modules.branding.image.${name}`) }),
    body: t('modules.branding.resetImageBody'),
    action: t('modules.branding.resetImage'),
  })
  if (confirmed) remove.mutate(name)
}
</script>

<template>
  <div class="max-w-3xl space-y-4">
    <form
      class="border-border bg-card space-y-4 rounded-xl border p-5"
      @submit.prevent="save.mutate()"
    >
      <header>
        <h2 class="text-base font-semibold">{{ t('modules.branding.identity') }}</h2>
        <p class="text-muted-foreground">{{ t('modules.branding.identityHint') }}</p>
      </header>
      <FormField :label="t('modules.branding.siteName')">
        <div class="flex items-center gap-2">
          <Input v-model="form.site_name" required maxlength="64" />
          <IconButton
            v-if="canResetSiteName"
            :label="t('modules.branding.reset')"
            :disabled="resetSite.isPending.value"
            @click="resetSiteName"
          >
            <RotateCcw />
          </IconButton>
        </div>
      </FormField>
      <div class="grid gap-4 sm:grid-cols-2">
        <FormField
          v-for="key in ['primary', 'primary_dark'] as const"
          :key
          :label="t(`modules.branding.${key}`)"
          :hint="t(`modules.branding.${key}Hint`)"
        >
          <div class="flex items-center gap-2">
            <input
              type="color"
              class="border-border h-9 w-12 cursor-pointer rounded-md border bg-transparent p-1"
              :value="shown(key)"
              :aria-label="t(`modules.branding.${key}`)"
              @input="form[key] = ($event.target as HTMLInputElement).value"
            />
            <Input
              v-model="form[key]"
              class="font-mono"
              :placeholder="t('modules.branding.platformColour')"
              pattern="#[0-9a-fA-F]{6}"
              maxlength="7"
            />
            <IconButton
              v-if="form[key]"
              :label="t('modules.branding.reset')"
              @click="form[key] = ''"
            >
              <RotateCcw />
            </IconButton>
          </div>
        </FormField>
      </div>
      <div class="flex items-center gap-3">
        <span
          v-for="key in ['primary', 'primary_dark'] as const"
          :key
          class="rounded-md px-3 py-1.5 text-xs font-medium"
          :style="{ background: shown(key), color: foreground(shown(key)) }"
          >{{ t(`modules.branding.${key === 'primary' ? 'light' : 'dark'}`) }}</span
        >
        <Button class="ml-auto" type="submit" :disabled="!dirty" :loading="save.isPending.value">
          {{ t('common.save') }}
        </Button>
      </div>
    </form>

    <section class="border-border bg-card space-y-4 rounded-xl border p-5">
      <header>
        <h2 class="text-base font-semibold">{{ t('modules.branding.images') }}</h2>
        <p class="text-muted-foreground">{{ t('modules.branding.imagesHint') }}</p>
      </header>
      <ul class="divide-border divide-y">
        <li v-for="name in IMAGES" :key="name" class="flex flex-wrap items-center gap-4 py-3">
          <div
            class="bg-muted flex shrink-0 items-center justify-center overflow-hidden rounded-lg"
            :class="wide(name) ? 'h-16 w-28' : 'size-16'"
          >
            <img
              v-if="brand?.[name] && !broken[name]"
              :src="brand[name]"
              alt=""
              class="size-full"
              :class="wide(name) ? 'object-cover' : 'object-contain p-1'"
              @error="broken[name] = true"
            />
            <BrandMark v-else-if="name === 'logo'" class="size-10" />
            <span v-else class="text-muted-foreground text-xs">{{
              t('modules.branding.default')
            }}</span>
          </div>
          <div class="min-w-0 flex-1">
            <p class="font-medium">{{ t(`modules.branding.image.${name}`) }}</p>
            <p class="text-muted-foreground text-xs">
              {{ t(`modules.branding.imageHint.${name}`) }}
            </p>
          </div>
          <div class="flex flex-wrap items-center gap-2">
            <Button variant="outline" size="sm" as-child>
              <label class="cursor-pointer">
                <ImageUp />{{ t('modules.branding.upload') }}
                <input
                  type="file"
                  class="sr-only"
                  :accept="ACCEPT"
                  :aria-label="t(`modules.branding.image.${name}`)"
                  @change="picked(name, $event)"
                />
              </label>
            </Button>
            <Button
              v-if="name === 'logo' && brand?.logo && !broken.logo"
              variant="outline"
              size="sm"
              :loading="loadLogo.isPending.value"
              @click="loadLogo.mutate()"
            >
              <Crop />{{ t('modules.branding.crop') }}
            </Button>
            <Button
              v-if="brand?.[name]"
              variant="ghost"
              size="sm"
              :loading="removing === name && remove.isPending.value"
              @click="confirmResetImage(name)"
            >
              <RotateCcw />{{ t('modules.branding.resetImage') }}
            </Button>
          </div>
        </li>
      </ul>
    </section>

    <ImageCropDialog
      v-model:open="cropping"
      :file="cropFile"
      :title="t('modules.branding.cropLogoTitle')"
      :description="t('modules.branding.cropLogoHint')"
      :output-size="512"
      :max-bytes="512 * 1024"
      allow-original
      :loading="upload.isPending.value"
      @save="(file) => upload.mutate({ name: 'logo', file })"
    />
  </div>
</template>
