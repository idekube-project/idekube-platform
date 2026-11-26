<script setup lang="ts">
import { RotateCcw, ZoomIn, ZoomOut } from 'lucide-vue-next'
import { computed, onBeforeUnmount, reactive, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import IconButton from '@/components/common/IconButton.vue'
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
  zoomAroundCenter,
  type CropState,
} from '@/lib/imageCrop'

const BOX_SIZE = 256

const open = defineModel<boolean>('open', { required: true })
const props = defineProps<{
  file: File | null
  title: string
  description?: string
  outputSize?: number
  maxBytes?: number
  allowOriginal?: boolean
  loading?: boolean
}>()
const emit = defineEmits<{ save: [file: File] }>()

const { t } = useI18n()
const imgEl = useTemplateRef<HTMLImageElement>('imgEl')

const objectUrl = ref('')
const natural = reactive({ width: 0, height: 0 })
const state = reactive<CropState>({ ...DEFAULT_CROP })
const error = ref('')
const exporting = ref(false)

const isSvg = computed(
  () =>
    !!props.file &&
    (props.file.type === 'image/svg+xml' || props.file.name.toLowerCase().endsWith('.svg')),
)
const ready = computed(() => natural.width > 0 && natural.height > 0 && !error.value)
const isDefault = computed(
  () => state.zoom === DEFAULT_CROP.zoom && state.offsetX === 0 && state.offsetY === 0,
)
const style = computed(() =>
  ready.value ? cropImageStyle(natural.width, natural.height, BOX_SIZE, state) : undefined,
)
const zoomPercent = computed(() => `${Math.round(state.zoom * 100)}%`)

function revoke() {
  if (objectUrl.value) {
    URL.revokeObjectURL(objectUrl.value)
    objectUrl.value = ''
  }
}

function resetCrop() {
  Object.assign(state, DEFAULT_CROP)
}

watch(
  [open, () => props.file],
  ([isOpen, file]) => {
    revoke()
    natural.width = 0
    natural.height = 0
    error.value = ''
    resetCrop()
    if (isOpen && file) {
      objectUrl.value = URL.createObjectURL(file)
    }
  },
  { immediate: true },
)

onBeforeUnmount(revoke)

function onLoad(event: Event) {
  const el = event.target as HTMLImageElement
  natural.width = el.naturalWidth || 512
  natural.height = el.naturalHeight || 512
  error.value = ''
  resetCrop()
}

function onError() {
  error.value = t('crop.loadFailed')
}

function setZoom(next: number) {
  if (!ready.value) return
  Object.assign(state, zoomAroundCenter(state, next, natural.width, natural.height, BOX_SIZE))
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

function onPointerDown(event: PointerEvent) {
  if (!ready.value || (event.button !== 0 && event.pointerType === 'mouse')) return
  const target = event.currentTarget as HTMLElement
  target.setPointerCapture(event.pointerId)
  dragging = true
  dragPointer = event.pointerId
  dragStartX = event.clientX
  dragStartY = event.clientY
  originX = state.offsetX
  originY = state.offsetY
}

function onPointerMove(event: PointerEvent) {
  if (!dragging || event.pointerId !== dragPointer || !ready.value) return
  const clamped = clampOffset(
    originX + (event.clientX - dragStartX),
    originY + (event.clientY - dragStartY),
    natural.width,
    natural.height,
    BOX_SIZE,
    state.zoom,
  )
  state.offsetX = clamped.offsetX
  state.offsetY = clamped.offsetY
}

function onPointerUp(event: PointerEvent) {
  if (event.pointerId !== dragPointer) return
  dragging = false
  dragPointer = -1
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
        natural.width,
        natural.height,
        BOX_SIZE,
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
        natural.width,
        natural.height,
        BOX_SIZE,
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
        natural.width,
        natural.height,
        BOX_SIZE,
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
        natural.width,
        natural.height,
        BOX_SIZE,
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
  if (!ready.value || !imgEl.value) return
  exporting.value = true
  error.value = ''
  try {
    const cropped = await exportCroppedImage(
      imgEl.value,
      state,
      BOX_SIZE,
      props.outputSize ?? 512,
      props.maxBytes ?? 512 * 1024,
    )
    emit('save', cropped)
  } catch {
    error.value = t('crop.exportFailed')
  } finally {
    exporting.value = false
  }
}

function uploadOriginal() {
  if (props.file) emit('save', props.file)
}
</script>

<template>
  <Dialog v-model:open="open">
    <DialogContent class="sm:max-w-lg" :aria-describedby="description ? undefined : ''">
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

        <div class="flex flex-col items-center gap-5 sm:flex-row sm:items-start">
          <div class="space-y-2">
            <div
              role="application"
              tabindex="0"
              :aria-label="t('crop.dragHint')"
              class="border-border bg-muted focus-visible:ring-ring relative size-64 shrink-0 cursor-grab touch-none overflow-hidden rounded-xl border select-none focus-visible:ring-2 focus-visible:outline-none active:cursor-grabbing"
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

          <div v-if="ready" class="flex flex-row gap-4 sm:flex-col">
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

        <p v-if="allowOriginal && isSvg" class="text-muted-foreground text-xs">
          {{ t('crop.svgHint') }}
        </p>
      </div>

      <DialogFooter class="gap-2 pt-2">
        <Button variant="outline" @click="open = false">{{ t('common.cancel') }}</Button>
        <Button
          v-if="allowOriginal && isSvg"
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
