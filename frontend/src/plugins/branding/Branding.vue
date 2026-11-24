<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { ImageUp, RotateCcw, Trash2 } from 'lucide-vue-next'
import { computed, reactive, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap } from '@/api/client'
import { apiQuery } from '@/api/query'
import BrandMark from '@/components/BrandMark.vue'
import { Button } from '@/components/ui/button'
import FormField from '@/components/common/FormField.vue'
import IconButton from '@/components/common/IconButton.vue'
import { Input } from '@/components/ui/input'
import { useAction } from '@/composables/action'
import { useModules } from '@/composables/modules'
import { foreground, lightened, type Brand } from './brand'

type Image = 'logo' | 'favicon' | 'login_background' | 'background'
const IMAGES: Image[] = ['logo', 'favicon', 'login_background', 'background']
// Backdrops are shown as they cover a page; the others whole.
const wide = (name: Image) => name === 'login_background' || name === 'background'
const ACCEPT = 'image/png,image/jpeg,image/gif,image/webp,image/svg+xml,image/x-icon'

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
    const value = (name: string) => all.find((s) => s.name === name)?.value ?? {}
    return {
      ...(value('branding') as { primary: string; primary_dark: string }),
      site_name: (value('platform') as { site_name: string }).site_name,
    }
  },
})
const form = reactive({ site_name: '', primary: '', primary_dark: '' })
watch(stored, (s) => s && Object.assign(form, s), { immediate: true })
const dirty = computed(
  () =>
    !!stored.value &&
    (['site_name', 'primary', 'primary_dark'] as const).some((k) => form[k] !== stored.value![k]),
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

const upload = useAction(
  ({ name, file }: { name: Image; file: File }) =>
    unwrap(
      api.PUT('/v1/branding/images/{name}', {
        params: { path: { name } },
        body: file as never,
        bodySerializer: (body) => body as never,
        headers: { 'content-type': file.type },
      }),
    ),
  { invalidate: ['meta'], success: () => t('modules.branding.uploaded') },
)
const remove = useAction(
  (name: Image) => unwrap(api.DELETE('/v1/branding/images/{name}', { params: { path: { name } } })),
  { invalidate: ['meta'], success: () => t('modules.branding.removed') },
)
function picked(name: Image, event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (file) upload.mutate({ name, file })
  input.value = ''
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
        <Input v-model="form.site_name" required maxlength="64" />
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
        <li v-for="name in IMAGES" :key="name" class="flex items-center gap-4 py-3">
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
            <BrandMark v-else-if="name === 'logo' && broken[name]" class="size-10" />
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
          <IconButton
            v-if="brand?.[name]"
            :label="t('modules.branding.remove')"
            @click="remove.mutate(name)"
          >
            <Trash2 />
          </IconButton>
        </li>
      </ul>
    </section>
  </div>
</template>
