<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { useEventListener } from '@vueuse/core'
import { CircleAlert, Crop, ImageUp, RotateCcw, TriangleAlert } from 'lucide-vue-next'
import { computed, reactive, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { onBeforeRouteLeave } from 'vue-router'
import { api, unwrap } from '@/api/client'
import { apiQuery } from '@/api/query'
import BrandMark from '@/components/BrandMark.vue'
import CheckedInput from '@/components/common/CheckedInput.vue'
import FormField from '@/components/common/FormField.vue'
import IconButton from '@/components/common/IconButton.vue'
import ImageCropDialog from '@/components/common/ImageCropDialog.vue'
import State from '@/components/common/State.vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useMe } from '@/composables/me'
import { useModules } from '@/composables/modules'
import { activeFavicon } from '@/composables/theme'
import { toast } from '@/composables/toast'
import { errorText } from '@/i18n/errors'
import { MAX_SOURCE_BYTES, formatBytes, type AspectPreset } from '@/lib/imageCrop'
import type { Rule } from '@/lib/rules'
import {
  DARK_SURFACES,
  LIGHT_SURFACES,
  MIN_SURFACE_CONTRAST,
  foreground,
  isHexColor,
  lightened,
  surfaceContrast,
  type Brand,
} from './brand'

type Image = 'logo' | 'favicon' | 'login_background' | 'background'
const IMAGES: Image[] = ['logo', 'favicon', 'login_background', 'background']
// Backdrops are shown as they cover a page; the others whole.
const wide = (name: Image) => name === 'login_background' || name === 'background'
const ACCEPT_ICON =
  '.svg,image/svg+xml,image/png,image/webp,image/jpeg,image/gif,image/x-icon,image/vnd.microsoft.icon,.ico'
const ACCEPT_BACKDROP = 'image/png,image/jpeg,image/webp,image/gif,.svg,image/svg+xml'
const DEFAULT_SITE_NAME = 'IDEKube'
const ICO_TYPES = new Set(['image/x-icon', 'image/vnd.microsoft.icon'])
const colourRule: Rule = { pattern: '^(#[0-9a-fA-F]{6})?$', maxLength: 7 }

const { t } = useI18n()
const { can } = useMe()
const fieldId = useId()
const colourId = (key: 'primary' | 'primary_dark') => `${fieldId}-${key}`
const { told } = useModules()
const brand = computed(() => told<Brand>('branding'))
const broken = reactive<Partial<Record<Image, boolean>>>({})
const autoFaviconBroken = ref(false)
watch(brand, (next, prev) => {
  for (const name of IMAGES) if (next?.[name] !== prev?.[name]) broken[name] = false
})
watch(
  () => activeFavicon.value.href,
  () => (autoFaviconBroken.value = false),
)

// The colours and site name, as the settings hold them.
const {
  data: stored,
  error,
  isPending,
  refetch,
} = useQuery({
  ...apiQuery('/v1/settings'),
  select: (all) => {
    const section = (name: string) => all.find((s) => s.name === name)
    const branding = (section('branding')?.value ?? {}) as {
      primary: string
      primary_dark: string
    }
    const platform = section('platform')
    return {
      primary: branding.primary ?? '',
      primary_dark: branding.primary_dark ?? '',
      site_name:
        (platform?.value as { site_name: string } | undefined)?.site_name ?? DEFAULT_SITE_NAME,
      site_name_overridden: platform?.overridden?.includes('site_name') ?? false,
    }
  },
})
const form = reactive({ site_name: '', primary: '', primary_dark: '' })
watch(
  stored,
  (next, prev) => {
    if (!next) return
    if (!prev) {
      Object.assign(form, {
        site_name: next.site_name,
        primary: next.primary,
        primary_dark: next.primary_dark,
      })
      return
    }
    // Preserve unsaved edits across background refetches and partial-save syncs.
    for (const key of ['site_name', 'primary', 'primary_dark'] as const) {
      if (form[key] === prev[key]) form[key] = next[key]
    }
  },
  { immediate: true },
)
const dirty = computed(
  () =>
    !!stored.value &&
    (['site_name', 'primary', 'primary_dark'] as const).some((k) => form[k] !== stored.value![k]),
)
const hasInvalidColour = computed(
  () =>
    (form.primary !== '' && !isHexColor(form.primary)) ||
    (form.primary_dark !== '' && !isHexColor(form.primary_dark)),
)
const canResetSiteName = computed(
  () => form.site_name !== DEFAULT_SITE_NAME || !!stored.value?.site_name_overridden,
)

onBeforeRouteLeave(
  () =>
    !dirty.value ||
    confirm({
      title: t('form.discardTitle'),
      body: t('form.discardBody'),
      action: t('form.discard'),
    }),
)
useEventListener(window, 'beforeunload', (event) => dirty.value && event.preventDefault())

// What a colour picker and live preview show for an empty or incomplete colour: the one in use.
const shown = (key: 'primary' | 'primary_dark') =>
  (isHexColor(form[key]) ? form[key] : '') ||
  (key === 'primary_dark' && isHexColor(form.primary) ? lightened(form.primary) : '') ||
  (key === 'primary' ? '#26707f' : '#4fb3c4')

const previews = computed(() =>
  (
    [
      {
        key: 'primary' as const,
        theme: 'light' as const,
        surface: LIGHT_SURFACES[0],
        text: '#0f172a',
        border: '#e2e8f0',
      },
      {
        key: 'primary_dark' as const,
        theme: 'dark' as const,
        surface: DARK_SURFACES[0],
        text: '#e7ecef',
        border: '#30373f',
      },
    ] as const
  ).map((item) => {
    const colour = shown(item.key)
    const ratio = surfaceContrast(colour, item.theme)
    return {
      ...item,
      colour,
      onColour: foreground(colour),
      ratio: ratio.toFixed(1),
      lowContrast: ratio < MIN_SURFACE_CONTRAST,
    }
  }),
)

const patchSetting = (name: string, body: object) =>
  unwrap(api.PATCH('/v1/settings/{name}', { params: { path: { name } }, body: body as never }))

const save = useAction(
  async () => {
    await patchSetting('branding', { primary: form.primary, primary_dark: form.primary_dark })
    if (form.site_name !== stored.value?.site_name)
      await patchSetting('platform', { site_name: form.site_name })
  },
  {
    invalidate: ['settings', 'meta'],
    invalidateOnError: true,
    success: () => t('modules.branding.saved'),
  },
)

const resetSite = useAction(() => patchSetting('platform', { site_name: null }), {
  invalidate: ['settings', 'meta'],
  success: () => t('modules.branding.siteNameReset'),
  done: () => {
    form.site_name = stored.value?.site_name ?? DEFAULT_SITE_NAME
  },
})
function resetSiteName() {
  if (stored.value?.site_name_overridden) resetSite.mutate()
  else form.site_name = DEFAULT_SITE_NAME
}

type ImageOp =
  | { kind: 'idle' }
  | { kind: 'loading'; target: Image }
  | { kind: 'cropping'; target: Image; file: File }
  | { kind: 'uploading'; target: Image; file: File | null; fromCrop: boolean }
  | { kind: 'removing'; target: Image }

const imageOp = ref<ImageOp>({ kind: 'idle' })
const cropTarget = computed<Image>(() =>
  imageOp.value.kind === 'cropping' ||
  (imageOp.value.kind === 'uploading' && imageOp.value.fromCrop)
    ? imageOp.value.target
    : 'logo',
)
const cropOpen = computed(
  () =>
    imageOp.value.kind === 'cropping' ||
    (imageOp.value.kind === 'uploading' && imageOp.value.fromCrop),
)
const cropFile = computed<File | null>(() =>
  imageOp.value.kind === 'cropping' ||
  (imageOp.value.kind === 'uploading' && imageOp.value.fromCrop)
    ? imageOp.value.file
    : null,
)
const imageBusy = computed(() => imageOp.value.kind !== 'idle')
function closeCrop() {
  if (imageOp.value.kind === 'cropping') imageOp.value = { kind: 'idle' }
}

const fileInputs = new Map<Image, HTMLInputElement>()
function setFileInput(name: Image, el: unknown) {
  if (el instanceof HTMLInputElement) fileInputs.set(name, el)
  else fileInputs.delete(name)
}
function openFilePicker(name: Image) {
  if (imageBusy.value) return
  fileInputs.get(name)?.click()
}

const backdropPresets = computed<AspectPreset[]>(() => [
  { id: '16:9', label: '16:9', ratio: 16 / 9 },
  { id: '16:10', label: '16:10', ratio: 16 / 10 },
  { id: '4:3', label: '4:3', ratio: 4 / 3 },
  { id: 'original', label: t('crop.aspectOriginal') },
])

const cropConfig = computed(() => {
  switch (cropTarget.value) {
    case 'favicon':
      return {
        title: t('modules.branding.cropFaviconTitle'),
        description: t('modules.branding.cropFaviconHint'),
        mode: 'square' as const,
        outputSize: 256,
        maxWidth: undefined,
        maxHeight: undefined,
        maxBytes: 256 * 1024,
        preferLossless: true,
        allowOriginal: true,
        aspectPresets: undefined,
        defaultAspect: undefined,
        filename: 'favicon',
      }
    case 'login_background':
    case 'background':
      return {
        title: t('modules.branding.cropBackdropTitle', {
          name: t(`modules.branding.image.${cropTarget.value}`),
        }),
        description: t('modules.branding.cropBackdropHint'),
        mode: 'backdrop' as const,
        outputSize: undefined,
        maxWidth: 2560,
        maxHeight: 1440,
        maxBytes: 4 * 1024 * 1024,
        preferLossless: false,
        allowOriginal: true,
        aspectPresets: backdropPresets.value,
        defaultAspect: '16:9',
        filename: cropTarget.value.replace('_', '-'),
      }
    default:
      return {
        title: t('modules.branding.cropLogoTitle'),
        description: t('modules.branding.cropLogoHint'),
        mode: 'square' as const,
        outputSize: 512,
        maxWidth: undefined,
        maxHeight: undefined,
        maxBytes: 512 * 1024,
        preferLossless: true,
        allowOriginal: true,
        aspectPresets: undefined,
        defaultAspect: undefined,
        filename: 'logo',
      }
  }
})

function contentTypeOf(file: File): string {
  if (file.type) return file.type
  const lower = file.name.toLowerCase()
  if (lower.endsWith('.svg')) return 'image/svg+xml'
  if (lower.endsWith('.ico')) return 'image/x-icon'
  if (lower.endsWith('.webp')) return 'image/webp'
  if (lower.endsWith('.jpg') || lower.endsWith('.jpeg')) return 'image/jpeg'
  if (lower.endsWith('.gif')) return 'image/gif'
  return 'image/png'
}

function isIco(file: File): boolean {
  return ICO_TYPES.has(file.type) || file.name.toLowerCase().endsWith('.ico')
}

function isSvg(file: File): boolean {
  return file.type === 'image/svg+xml' || file.name.toLowerCase().endsWith('.svg')
}

function canAdjust(name: Image): boolean {
  if (!brand.value?.[name] || broken[name]) return false
  if (name === 'favicon' && brand.value.favicon_type && ICO_TYPES.has(brand.value.favicon_type)) {
    return false
  }
  return true
}

const upload = useAction(
  ({ name, file, fromCrop }: { name: Image; file: File; fromCrop: boolean }) => {
    imageOp.value = {
      kind: 'uploading',
      target: name,
      file: fromCrop ? cropFile.value : null,
      fromCrop,
    }
    return unwrap(
      api.PUT('/v1/branding/images/{name}', {
        params: { path: { name } },
        body: file as never,
        bodySerializer: (body) => body as never,
        headers: { 'content-type': contentTypeOf(file) },
      }),
    )
  },
  {
    invalidate: ['meta'],
    success: () => t('modules.branding.uploaded'),
    done: () => {
      imageOp.value = { kind: 'idle' }
    },
    onError: () => {
      const current = imageOp.value
      if (current.kind === 'uploading' && current.fromCrop && current.file) {
        imageOp.value = { kind: 'cropping', target: current.target, file: current.file }
      } else {
        imageOp.value = { kind: 'idle' }
      }
    },
  },
)
const remove = useAction(
  (name: Image) => {
    imageOp.value = { kind: 'removing', target: name }
    return unwrap(api.DELETE('/v1/branding/images/{name}', { params: { path: { name } } }))
  },
  {
    invalidate: ['meta'],
    success: () => t('modules.branding.removed'),
    done: () => {
      imageOp.value = { kind: 'idle' }
    },
    onError: () => {
      imageOp.value = { kind: 'idle' }
    },
  },
)

function picked(name: Image, event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file || imageBusy.value) return
  if (file.size > MAX_SOURCE_BYTES) {
    toast.error(t('modules.branding.fileTooLarge', { max: formatBytes(MAX_SOURCE_BYTES) }))
    return
  }
  // ICO files cannot be edited on canvas; SVG favicons within 256 KiB upload directly as crisp vectors.
  if (isIco(file) || (name === 'favicon' && isSvg(file) && file.size <= 256 * 1024)) {
    upload.mutate({ name, file, fromCrop: false })
    return
  }
  imageOp.value = { kind: 'cropping', target: name, file }
}

const EXT_FOR_MIME: Record<string, string> = {
  'image/svg+xml': 'svg',
  'image/webp': 'webp',
  'image/jpeg': 'jpg',
  'image/gif': 'gif',
  'image/png': 'png',
}

// Always load via the same-origin API route so canvas re-cropping never trips
// cross-origin restrictions when branding images are distributed via a CDN.
const loadImage = useAction(
  async (name: Image) => {
    imageOp.value = { kind: 'loading', target: name }
    const blob = (await unwrap(
      api.GET('/v1/branding/images/{name}', {
        params: { path: { name } },
        parseAs: 'blob',
        cache: 'no-cache',
      }),
    )) as unknown as Blob
    const type = blob.type || 'image/png'
    const ext = EXT_FOR_MIME[type] ?? 'png'
    imageOp.value = {
      kind: 'cropping',
      target: name,
      file: new File([blob], `${name}.${ext}`, { type }),
    }
  },
  {
    invalidate: [],
    onError: () => {
      imageOp.value = { kind: 'idle' }
    },
  },
)

async function confirmResetImage(name: Image) {
  if (imageBusy.value) return
  const confirmed = await confirm({
    title: t('modules.branding.resetImageTitle', { name: t(`modules.branding.image.${name}`) }),
    body: t('modules.branding.resetImageBody'),
    action: t('modules.branding.resetImage'),
  })
  if (confirmed) remove.mutate(name)
}
</script>

<template>
  <State
    v-if="error && !stored"
    :icon="CircleAlert"
    tone="danger"
    :title="t('table.loadFailed')"
    :body="errorText(error)"
  >
    <Button variant="outline" size="sm" @click="refetch()">{{ t('common.retry') }}</Button>
  </State>
  <div v-else-if="isPending && !stored" class="max-w-3xl space-y-4" aria-busy="true">
    <Skeleton class="h-72 rounded-xl" />
    <Skeleton class="h-80 rounded-xl" />
  </div>
  <div v-else class="max-w-3xl space-y-4">
    <form
      class="border-border bg-card space-y-4 rounded-xl border p-5"
      @submit.prevent="!hasInvalidColour && save.mutate()"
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
          :for="colourId(key)"
          :label="t(`modules.branding.${key}`)"
          :hint="t(`modules.branding.${key}Hint`)"
        >
          <div class="flex items-start gap-2">
            <input
              type="color"
              class="border-border h-9 w-12 shrink-0 cursor-pointer rounded-md border bg-transparent p-1"
              :value="shown(key)"
              :aria-label="
                t('modules.branding.colourPicker', { name: t(`modules.branding.${key}`) })
              "
              @input="form[key] = ($event.target as HTMLInputElement).value"
            />
            <div class="min-w-0 flex-1 space-y-1">
              <CheckedInput
                :id="colourId(key)"
                v-model="form[key]"
                class="font-mono"
                :placeholder="t('modules.branding.platformColour')"
                :rule="colourRule"
              />
            </div>
            <IconButton
              v-if="form[key]"
              class="mt-0.5 shrink-0"
              :label="t('modules.branding.reset')"
              @click="form[key] = ''"
            >
              <RotateCcw />
            </IconButton>
          </div>
        </FormField>
      </div>
      <div class="grid gap-3 sm:grid-cols-2">
        <div
          v-for="preview in previews"
          :key="preview.key"
          class="space-y-2 rounded-lg border p-3"
          :style="{
            background: preview.surface,
            color: preview.text,
            borderColor: preview.border,
          }"
        >
          <div class="flex flex-wrap items-center gap-2.5">
            <span class="text-xs font-medium opacity-75">
              {{ t(`modules.branding.${preview.theme}`) }}
            </span>
            <span
              class="rounded-md px-2.5 py-1 text-xs font-medium"
              :style="{ background: preview.colour, color: preview.onColour }"
            >
              {{ t('modules.branding.previewButton') }}
            </span>
            <span
              class="text-xs font-medium underline underline-offset-4"
              :style="{ color: preview.colour }"
            >
              {{ t('modules.branding.previewLink') }}
            </span>
          </div>
        </div>
      </div>
      <div v-if="previews.some((p) => p.lowContrast)" class="space-y-1.5" role="status">
        <p
          v-for="preview in previews.filter((p) => p.lowContrast)"
          :key="preview.key"
          class="text-warning flex items-start gap-2 text-xs"
        >
          <TriangleAlert class="mt-0.5 size-3.5 shrink-0" aria-hidden="true" />
          <span>
            {{
              t(
                preview.theme === 'light'
                  ? 'modules.branding.lowContrastLight'
                  : 'modules.branding.lowContrastDark',
                { ratio: preview.ratio },
              )
            }}
          </span>
        </p>
      </div>
      <div class="flex items-center justify-end gap-3">
        <Button
          type="submit"
          :disabled="!dirty || hasInvalidColour"
          :loading="save.isPending.value"
        >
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
            class="flex shrink-0 items-center justify-center overflow-hidden rounded-lg"
            :class="[
              wide(name) ? 'h-16 w-28' : 'size-16',
              brand?.[name] && broken[name] ? 'bg-warning/10 text-warning' : 'bg-muted',
            ]"
          >
            <img
              v-if="brand?.[name] && !broken[name]"
              :src="brand[name]"
              alt=""
              class="size-full"
              :class="wide(name) ? 'object-cover' : 'object-contain p-1'"
              @error="broken[name] = true"
            />
            <TriangleAlert
              v-else-if="brand?.[name] && broken[name]"
              class="size-5"
              aria-hidden="true"
            />
            <img
              v-else-if="
                name === 'favicon' && !brand?.favicon && activeFavicon.href && !autoFaviconBroken
              "
              :src="activeFavicon.href"
              alt=""
              class="size-10 object-contain"
              @error="autoFaviconBroken = true"
            />
            <BrandMark
              v-else-if="name === 'logo' || (name === 'favicon' && !brand?.favicon)"
              class="size-10"
            />
            <span v-else class="text-muted-foreground text-xs">{{
              t('modules.branding.default')
            }}</span>
          </div>
          <div class="min-w-0 flex-1">
            <p class="font-medium">{{ t(`modules.branding.image.${name}`) }}</p>
            <p class="text-muted-foreground text-xs">
              {{ t(`modules.branding.imageHint.${name}`) }}
            </p>
            <p
              v-if="brand?.[name] && broken[name]"
              role="alert"
              class="text-warning mt-1 flex items-center gap-1.5 text-xs"
            >
              <TriangleAlert class="size-3.5 shrink-0" aria-hidden="true" />
              <span>{{ t('modules.branding.imageLoadFailed') }}</span>
            </p>
            <p
              v-else-if="name === 'favicon' && !brand?.favicon"
              class="text-muted-foreground mt-0.5 text-xs"
            >
              {{
                brand?.logo
                  ? t('modules.branding.faviconFollowsLogo')
                  : t('modules.branding.faviconFollowsTheme')
              }}
            </p>
          </div>
          <div class="flex flex-wrap items-center gap-2">
            <input
              :ref="(el) => setFileInput(name, el)"
              type="file"
              class="sr-only"
              tabindex="-1"
              :accept="wide(name) ? ACCEPT_BACKDROP : ACCEPT_ICON"
              :aria-label="t(`modules.branding.image.${name}`)"
              @change="picked(name, $event)"
            />
            <Button
              variant="outline"
              size="sm"
              :loading="
                imageOp.kind === 'uploading' && !imageOp.fromCrop && imageOp.target === name
              "
              :disabled="imageBusy"
              @click="openFilePicker(name)"
            >
              <ImageUp />{{ t('modules.branding.upload') }}
            </Button>
            <Button
              v-if="canAdjust(name)"
              variant="outline"
              size="sm"
              :loading="imageOp.kind === 'loading' && imageOp.target === name"
              :disabled="imageBusy"
              @click="!imageBusy && loadImage.mutate(name)"
            >
              <Crop />{{ t('modules.branding.crop') }}
            </Button>
            <Button
              v-if="brand?.[name]"
              variant="ghost"
              size="sm"
              :loading="imageOp.kind === 'removing' && imageOp.target === name"
              :disabled="imageBusy"
              @click="confirmResetImage(name)"
            >
              <RotateCcw />{{ t('modules.branding.resetImage') }}
            </Button>
          </div>
        </li>
      </ul>
      <p v-if="can('settings:read')" class="text-muted-foreground text-xs">
        {{ t('modules.branding.cdnTip') }}
        <RouterLink
          to="/settings?section=platform"
          class="text-primary font-medium underline-offset-4 hover:underline"
        >
          {{ t('modules.branding.platformSettings') }}
        </RouterLink>
      </p>
    </section>

    <ImageCropDialog
      :open="cropOpen"
      :file="cropFile"
      :title="cropConfig.title"
      :description="cropConfig.description"
      :mode="cropConfig.mode"
      :aspect-presets="cropConfig.aspectPresets"
      :default-aspect="cropConfig.defaultAspect"
      :output-size="cropConfig.outputSize"
      :max-width="cropConfig.maxWidth"
      :max-height="cropConfig.maxHeight"
      :max-bytes="cropConfig.maxBytes"
      :prefer-lossless="cropConfig.preferLossless"
      :filename="cropConfig.filename"
      :allow-original="cropConfig.allowOriginal"
      :loading="imageOp.kind === 'uploading' && imageOp.fromCrop"
      @update:open="(open) => !open && closeCrop()"
      @save="(file) => upload.mutate({ name: cropTarget, file, fromCrop: true })"
    />
  </div>
</template>
