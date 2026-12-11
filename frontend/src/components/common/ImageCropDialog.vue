<script setup lang="ts">
import { RotateCcw, ZoomIn, ZoomOut } from 'lucide-vue-next'
import { computed, onBeforeUnmount, reactive, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import IconButton from '@/components/common/IconButton.vue'
import Segmented from '@/components/common/Segmented.vue'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import {
  DEFAULT_CROP,
  MAX_ZOOM,
  MIN_ZOOM,
  clampOffset,
  cropImageStyle,
  exportCroppedImage,
  formatBytes,
  parseSvgDimensions,
  sourceCropRect,
  targetOutputDimensions,
  viewportDimensions,
  zoomAroundCenter,
  type AspectPreset,
  type CropState,
  type ExportedImage,
} from '@/lib/imageCrop'

const SQUARE_BOX = 256
const BACKDROP_MAX_W = 448
const BACKDROP_MAX_H = 252

const open = defineModel<boolean>('open', { required: true })
const props = withDefaults(
  defineProps<{
    file: File | null
    title: string
    description?: string
    mode?: 'square' | 'backdrop'
    aspectPresets?: AspectPreset[]
    defaultAspect?: string
    outputSize?: number
    maxWidth?: number
    maxHeight?: number
    maxBytes?: number
    preferLossless?: boolean
    filename?: string
    allowOriginal?: boolean
    loading?: boolean
  }>(),
  {
    mode: 'square',
    outputSize: 512,
    maxBytes: 512 * 1024,
    preferLossless: true,
    filename: 'image',
  },
)
const emit = defineEmits<{ save: [file: File] }>()

const { t } = useI18n()
const imgEl = useTemplateRef<HTMLImageElement>('imgEl')
const viewportEl = useTemplateRef<HTMLElement>('viewportEl')

type ImageState =
  | { status: 'empty' }
  | { status: 'loading'; url: string }
  | { status: 'load_error'; message: string }
  | { status: 'ready'; url: string; width: number; height: number }

type ExportState =
  | { status: 'idle' }
  | { status: 'exporting' }
  | { status: 'error'; message: string }

const imageState = ref<ImageState>({ status: 'empty' })
const exportState = ref<ExportState>({ status: 'idle' })
const state = reactive<CropState>({ ...DEFAULT_CROP })
const selectedAspect = ref('')
const estimating = ref(false)
const estimated = ref<{ key: string; result: ExportedImage } | null>(null)

const objectUrl = computed(() =>
  imageState.value.status === 'loading' || imageState.value.status === 'ready'
    ? imageState.value.url
    : '',
)
const natural = computed(() =>
  imageState.value.status === 'ready'
    ? { width: imageState.value.width, height: imageState.value.height }
    : { width: 0, height: 0 },
)
const ready = computed(() => imageState.value.status === 'ready')
const exporting = computed(() => exportState.value.status === 'exporting')
const error = computed(() => {
  if (imageState.value.status === 'load_error') return imageState.value.message
  if (exportState.value.status === 'error') return exportState.value.message
  return ''
})

let loadSeq = 0
let estimateSeq = 0
let estimateTimer: ReturnType<typeof setTimeout> | undefined

const isSvg = computed(
  () =>
    !!props.file &&
    (props.file.type === 'image/svg+xml' || props.file.name.toLowerCase().endsWith('.svg')),
)
const isDefault = computed(
  () => state.zoom === DEFAULT_CROP.zoom && state.offsetX === 0 && state.offsetY === 0,
)
const activePreset = computed(
  () => props.aspectPresets?.find((p) => p.id === selectedAspect.value) ?? props.aspectPresets?.[0],
)
const activeAspect = computed(() => {
  if (props.mode !== 'backdrop') return 1
  if (activePreset.value?.ratio) return activePreset.value.ratio
  if (natural.value.width > 0 && natural.value.height > 0)
    return natural.value.width / natural.value.height
  return 16 / 9
})
const viewport = computed(() =>
  props.mode === 'backdrop'
    ? viewportDimensions(activeAspect.value, BACKDROP_MAX_W, BACKDROP_MAX_H)
    : { width: SQUARE_BOX, height: SQUARE_BOX },
)
const style = computed(() =>
  ready.value
    ? cropImageStyle(natural.value.width, natural.value.height, viewport.value, state)
    : undefined,
)
const zoomPercent = computed(() => `${Math.round(state.zoom * 100)}%`)

const exportOptions = computed(() =>
  props.mode === 'backdrop'
    ? {
        maxWidth: props.maxWidth ?? 2560,
        maxHeight: props.maxHeight ?? 1440,
        maxBytes: props.maxBytes,
        preferLossless: props.preferLossless,
        filename: props.filename,
      }
    : {
        outputSize: props.outputSize,
        maxBytes: props.maxBytes,
        preferLossless: props.preferLossless,
        filename: props.filename,
      },
)

const targetDimensions = computed(() => {
  if (!ready.value) return null
  const rect = sourceCropRect(natural.value.width, natural.value.height, viewport.value, state)
  return targetOutputDimensions(rect, exportOptions.value)
})

const cropKey = computed(() =>
  [
    props.file?.name ?? '',
    props.file?.size ?? 0,
    props.mode,
    selectedAspect.value,
    Math.round(state.zoom * 1000),
    Math.round(state.offsetX * 10),
    Math.round(state.offsetY * 10),
  ].join(':'),
)

const currentEstimate = computed(() =>
  estimated.value && estimated.value.key === cropKey.value ? estimated.value.result : null,
)
const canUploadOriginal = computed(
  () => !!props.allowOriginal && isSvg.value && !!props.file && props.file.size <= props.maxBytes,
)
const svgTooLarge = computed(
  () => !!props.allowOriginal && isSvg.value && !!props.file && props.file.size > props.maxBytes,
)

const FORMAT_LABELS: Record<string, string> = {
  'image/png': 'PNG',
  'image/webp': 'WebP',
  'image/jpeg': 'JPEG',
}

function clearEstimateTimer() {
  if (estimateTimer !== undefined) {
    clearTimeout(estimateTimer)
    estimateTimer = undefined
  }
}

function revoke() {
  if (imageState.value.status === 'loading' || imageState.value.status === 'ready') {
    URL.revokeObjectURL(imageState.value.url)
  }
}

function resetCrop() {
  Object.assign(state, DEFAULT_CROP)
}

function scheduleEstimate() {
  clearEstimateTimer()
  if (!open.value || !ready.value || dragging) return
  const key = cropKey.value
  if (estimated.value?.key === key) {
    estimating.value = false
    return
  }
  estimating.value = true
  const seq = ++estimateSeq
  estimateTimer = setTimeout(async () => {
    if (!open.value || !ready.value || !imgEl.value || seq !== estimateSeq) return
    try {
      const result = await exportCroppedImage(
        imgEl.value,
        { ...state },
        viewport.value,
        exportOptions.value,
      )
      if (seq === estimateSeq && open.value) {
        estimated.value = { key, result }
      }
    } catch {
      if (seq === estimateSeq) estimated.value = null
    } finally {
      if (seq === estimateSeq) estimating.value = false
    }
  }, 250)
}

watch(
  [open, () => props.file, () => props.defaultAspect, () => props.aspectPresets],
  ([isOpen, file, defaultAspect, presets]) => {
    clearEstimateTimer()
    loadSeq++
    estimateSeq++
    dragging = false
    dragPointer = -1
    estimating.value = false
    estimated.value = null
    exportState.value = { status: 'idle' }
    revoke()
    selectedAspect.value = defaultAspect || presets?.[0]?.id || ''
    resetCrop()
    if (isOpen && file) {
      imageState.value = { status: 'loading', url: URL.createObjectURL(file) }
    } else {
      imageState.value = { status: 'empty' }
    }
  },
  { immediate: true },
)

watch(selectedAspect, () => {
  if (!ready.value) return
  resetCrop()
  scheduleEstimate()
})

watch([ready, cropKey], () => {
  if (ready.value) scheduleEstimate()
})

onBeforeUnmount(() => {
  clearEstimateTimer()
  revoke()
})

async function onLoad(event: Event) {
  const el = event.target as HTMLImageElement
  const seq = ++loadSeq
  const currentUrl =
    imageState.value.status === 'loading' || imageState.value.status === 'ready'
      ? imageState.value.url
      : ''
  if (!currentUrl) return
  let w = el.naturalWidth
  let h = el.naturalHeight
  if ((!w || !h) && isSvg.value && props.file) {
    const parsed = parseSvgDimensions(await props.file.text())
    if (seq !== loadSeq) return
    if (parsed) {
      w = parsed.width
      h = parsed.height
    }
  }
  imageState.value = { status: 'ready', url: currentUrl, width: w || 512, height: h || 512 }
  exportState.value = { status: 'idle' }
  resetCrop()
  scheduleEstimate()
}

function onError() {
  revoke()
  imageState.value = { status: 'load_error', message: t('crop.loadFailed') }
}

function setZoom(next: number) {
  if (!ready.value) return
  Object.assign(
    state,
    zoomAroundCenter(state, next, natural.value.width, natural.value.height, viewport.value),
  )
}

function onZoomInput(event: Event) {
  setZoom(Number((event.target as HTMLInputElement).value))
}

function onWheel(event: WheelEvent) {
  if (!ready.value) return
  const step = event.deltaY < 0 ? 0.15 : -0.15
  setZoom(state.zoom + step)
}

let dragging = false
let dragPointer = -1
let dragStartX = 0
let dragStartY = 0
let originX = 0
let originY = 0
let dragScale = 1

function onPointerDown(event: PointerEvent) {
  if (!ready.value || (event.button !== 0 && event.pointerType === 'mouse')) return
  const target = event.currentTarget as HTMLElement
  target.setPointerCapture(event.pointerId)
  clearEstimateTimer()
  dragging = true
  dragPointer = event.pointerId
  dragStartX = event.clientX
  dragStartY = event.clientY
  originX = state.offsetX
  originY = state.offsetY
  const rect = viewportEl.value?.getBoundingClientRect()
  dragScale = rect && rect.width > 0 ? viewport.value.width / rect.width : 1
}

function onPointerMove(event: PointerEvent) {
  if (!dragging || event.pointerId !== dragPointer || !ready.value) return
  const clamped = clampOffset(
    originX + (event.clientX - dragStartX) * dragScale,
    originY + (event.clientY - dragStartY) * dragScale,
    natural.value.width,
    natural.value.height,
    viewport.value,
    state.zoom,
  )
  state.offsetX = clamped.offsetX
  state.offsetY = clamped.offsetY
}

function onPointerUp(event: PointerEvent) {
  if (event.pointerId !== dragPointer) return
  dragging = false
  dragPointer = -1
  scheduleEstimate()
}

function onKeydown(event: KeyboardEvent) {
  if (!ready.value) return
  const pan = 12
  if (event.key === 'ArrowLeft') {
    event.preventDefault()
    Object.assign(
      state,
      clampOffset(
        state.offsetX - pan,
        state.offsetY,
        natural.value.width,
        natural.value.height,
        viewport.value,
        state.zoom,
      ),
    )
  } else if (event.key === 'ArrowRight') {
    event.preventDefault()
    Object.assign(
      state,
      clampOffset(
        state.offsetX + pan,
        state.offsetY,
        natural.value.width,
        natural.value.height,
        viewport.value,
        state.zoom,
      ),
    )
  } else if (event.key === 'ArrowUp') {
    event.preventDefault()
    Object.assign(
      state,
      clampOffset(
        state.offsetX,
        state.offsetY - pan,
        natural.value.width,
        natural.value.height,
        viewport.value,
        state.zoom,
      ),
    )
  } else if (event.key === 'ArrowDown') {
    event.preventDefault()
    Object.assign(
      state,
      clampOffset(
        state.offsetX,
        state.offsetY + pan,
        natural.value.width,
        natural.value.height,
        viewport.value,
        state.zoom,
      ),
    )
  } else if (event.key === '+' || event.key === '=') {
    event.preventDefault()
    setZoom(state.zoom + 0.2)
  } else if (event.key === '-') {
    event.preventDefault()
    setZoom(state.zoom - 0.2)
  } else if (event.key === '0') {
    event.preventDefault()
    resetCrop()
  }
}

async function confirmCrop() {
  if (!ready.value || !imgEl.value || exportState.value.status === 'exporting') return
  clearEstimateTimer()
  estimateSeq++
  estimating.value = false
  if (currentEstimate.value) {
    exportState.value = { status: 'idle' }
    emit('save', currentEstimate.value.file)
    return
  }
  exportState.value = { status: 'exporting' }
  try {
    const cropped = await exportCroppedImage(
      imgEl.value,
      state,
      viewport.value,
      exportOptions.value,
    )
    exportState.value = { status: 'idle' }
    emit('save', cropped.file)
  } catch {
    exportState.value = { status: 'error', message: t('crop.exportFailed') }
  }
}

function uploadOriginal() {
  if (!props.file) return
  const out =
    isSvg.value && props.file.type !== 'image/svg+xml'
      ? new File([props.file], props.file.name, { type: 'image/svg+xml' })
      : props.file
  emit('save', out)
}
</script>

<template>
  <Dialog v-model:open="open">
    <DialogContent
      :class="mode === 'backdrop' ? 'sm:max-w-2xl' : 'sm:max-w-lg'"
      :aria-describedby="description ? undefined : ''"
    >
      <DialogHeader>
        <DialogTitle>{{ title }}</DialogTitle>
        <DialogDescription v-if="description">{{ description }}</DialogDescription>
      </DialogHeader>

      <div class="space-y-4">
        <p
          v-if="error"
          role="alert"
          class="bg-destructive/10 text-destructive rounded-lg p-3 text-sm"
        >
          {{ error }}
        </p>

        <div
          v-if="mode === 'backdrop' && aspectPresets?.length"
          class="flex flex-wrap items-center justify-between gap-2"
        >
          <span class="text-muted-foreground text-xs font-medium">{{ t('crop.aspect') }}</span>
          <Segmented
            v-model="selectedAspect"
            :label="t('crop.aspect')"
            :options="aspectPresets.map((p) => ({ value: p.id, label: p.label }))"
          />
        </div>

        <div
          class="flex flex-col items-center gap-5"
          :class="mode === 'square' ? 'sm:flex-row sm:items-start' : ''"
        >
          <div class="flex max-w-full flex-col items-center space-y-2">
            <div
              ref="viewportEl"
              role="application"
              tabindex="0"
              :aria-label="t('crop.dragHint')"
              :style="{
                width: `${viewport.width}px`,
                aspectRatio: `${viewport.width} / ${viewport.height}`,
              }"
              class="border-border bg-muted focus-visible:ring-ring relative max-w-full shrink-0 cursor-grab touch-none overflow-hidden rounded-xl border select-none focus-visible:ring-2 focus-visible:outline-none active:cursor-grabbing"
              @pointerdown="onPointerDown"
              @pointermove="onPointerMove"
              @pointerup="onPointerUp"
              @pointercancel="onPointerUp"
              @wheel.prevent="onWheel"
              @keydown="onKeydown"
            >
              <img
                v-if="objectUrl"
                ref="imgEl"
                :src="objectUrl"
                alt=""
                draggable="false"
                class="pointer-events-none absolute max-h-none max-w-none"
                :class="ready ? 'opacity-100' : 'opacity-0'"
                :style="style"
                @load="onLoad"
                @error="onError"
              />
              <!-- Subtle rule-of-thirds guides -->
              <div
                aria-hidden="true"
                class="pointer-events-none absolute inset-0 grid grid-cols-3 grid-rows-3"
              >
                <span class="border-foreground/15 border-r border-b" />
                <span class="border-foreground/15 border-r border-b" />
                <span class="border-foreground/15 border-b" />
                <span class="border-foreground/15 border-r border-b" />
                <span class="border-foreground/15 border-r border-b" />
                <span class="border-foreground/15 border-b" />
                <span class="border-foreground/15 border-r" />
                <span class="border-foreground/15 border-r" />
                <span />
              </div>
            </div>
            <p class="text-muted-foreground text-center text-xs">{{ t('crop.dragHint') }}</p>
          </div>

          <div v-if="mode === 'square' && ready" class="flex flex-row gap-4 sm:flex-col">
            <p class="text-muted-foreground hidden text-xs font-medium sm:block">
              {{ t('crop.preview') }}
            </p>
            <div class="flex flex-col items-center gap-1">
              <div
                class="border-border bg-muted relative size-10 overflow-hidden rounded-xl border"
              >
                <img
                  :src="objectUrl"
                  alt=""
                  class="pointer-events-none absolute max-h-none max-w-none"
                  :style="style"
                />
              </div>
              <span class="text-muted-foreground text-[11px]">{{ t('crop.square') }}</span>
            </div>
            <div class="flex flex-col items-center gap-1">
              <div class="border-border bg-muted relative size-8 overflow-hidden rounded-lg border">
                <img
                  :src="objectUrl"
                  alt=""
                  class="pointer-events-none absolute max-h-none max-w-none"
                  :style="style"
                />
              </div>
              <span class="text-muted-foreground text-[11px]">{{ t('crop.compact') }}</span>
            </div>
            <div class="flex flex-col items-center gap-1">
              <div
                class="border-border bg-muted relative size-10 overflow-hidden rounded-full border"
              >
                <img
                  :src="objectUrl"
                  alt=""
                  class="pointer-events-none absolute max-h-none max-w-none"
                  :style="style"
                />
              </div>
              <span class="text-muted-foreground text-[11px]">{{ t('crop.circle') }}</span>
            </div>
          </div>
        </div>

        <div class="flex items-center gap-2">
          <IconButton
            :label="t('crop.zoomOut')"
            :disabled="!ready || state.zoom <= MIN_ZOOM"
            @click="setZoom(state.zoom - 0.25)"
          >
            <ZoomOut />
          </IconButton>
          <input
            type="range"
            :min="MIN_ZOOM"
            :max="MAX_ZOOM"
            step="0.01"
            :value="state.zoom"
            :disabled="!ready"
            :aria-label="t('crop.zoom')"
            class="accent-primary h-1.5 flex-1 cursor-pointer"
            @input="onZoomInput"
          />
          <IconButton
            :label="t('crop.zoomIn')"
            :disabled="!ready || state.zoom >= MAX_ZOOM"
            @click="setZoom(state.zoom + 0.25)"
          >
            <ZoomIn />
          </IconButton>
          <span class="text-muted-foreground w-11 text-right text-xs tabular-nums">
            {{ zoomPercent }}
          </span>
          <Button variant="ghost" size="xs" :disabled="!ready || isDefault" @click="resetCrop">
            <RotateCcw />{{ t('crop.reset') }}
          </Button>
        </div>

        <div
          v-if="ready && file"
          class="bg-muted/50 text-muted-foreground flex flex-wrap items-center justify-between gap-2 rounded-lg px-3 py-2 text-xs tabular-nums"
        >
          <span>
            {{
              t('crop.originalInfo', {
                width: Math.round(natural.width),
                height: Math.round(natural.height),
                size: formatBytes(file.size),
              })
            }}
          </span>
          <span v-if="currentEstimate" class="text-foreground font-medium">
            {{
              t('crop.outputInfo', {
                width: currentEstimate.width,
                height: currentEstimate.height,
                format: FORMAT_LABELS[currentEstimate.file.type] ?? currentEstimate.file.type,
                size: formatBytes(currentEstimate.file.size),
              })
            }}
          </span>
          <span v-else-if="targetDimensions">
            {{
              t('crop.outputTarget', {
                width: targetDimensions.width,
                height: targetDimensions.height,
              })
            }}
          </span>
        </div>

        <p v-if="svgTooLarge" class="text-warning text-xs">
          {{ t('crop.svgTooLarge', { limit: formatBytes(maxBytes) }) }}
        </p>
        <p v-else-if="canUploadOriginal" class="text-muted-foreground text-xs">
          {{ t('crop.svgHint') }}
        </p>
      </div>

      <DialogFooter class="gap-2 pt-2">
        <Button variant="outline" @click="open = false">{{ t('common.cancel') }}</Button>
        <Button
          v-if="canUploadOriginal"
          variant="outline"
          :loading="loading"
          @click="uploadOriginal"
        >
          {{ t('crop.uploadOriginal') }}
        </Button>
        <Button :disabled="!ready" :loading="loading || exporting" @click="confirmCrop">
          {{ t('common.save') }}
        </Button>
      </DialogFooter>
    </DialogContent>
  </Dialog>
</template>
