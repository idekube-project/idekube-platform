export const MIN_ZOOM = 1
export const MAX_ZOOM = 4
export const MAX_SOURCE_BYTES = 50 * 1024 * 1024

export interface CropState {
  zoom: number
  offsetX: number
  offsetY: number
}

export interface CropRect {
  sx: number
  sy: number
  sw: number
  sh: number
}

export interface ViewportSize {
  width: number
  height: number
}

export interface OutputSize {
  width: number
  height: number
}

export interface AspectPreset {
  id: string
  label: string
  /** Width / height ratio; undefined uses the source image's natural aspect ratio. */
  ratio?: number
}

export interface ExportOptions {
  /** Fixed square output size (logo/favicon mode). */
  outputSize?: number
  /** Maximum output width when preserving aspect ratio without upscaling (backdrop mode). */
  maxWidth?: number
  /** Maximum output height when preserving aspect ratio without upscaling (backdrop mode). */
  maxHeight?: number
  /** Maximum byte size guaranteed for the returned file. */
  maxBytes?: number
  /** Try lossless PNG before lossy WebP/JPEG (best for icons/logos with alpha). */
  preferLossless?: boolean
  /** Output filename stem without extension. */
  filename?: string
}

export interface ExportedImage {
  file: File
  width: number
  height: number
}

export type EncodedImageType = 'image/png' | 'image/webp' | 'image/jpeg'

export type ImageEncoder = (
  width: number,
  height: number,
  type: EncodedImageType,
  quality?: number,
) => Promise<Blob | null>

export interface CompressedResult {
  blob: Blob
  width: number
  height: number
  type: EncodedImageType
}

export const DEFAULT_CROP: CropState = { zoom: 1, offsetX: 0, offsetY: 0 }

function normalizeViewport(box: number | ViewportSize): ViewportSize {
  return typeof box === 'number' ? { width: box, height: box } : box
}

export function clampZoom(zoom: number): number {
  if (!Number.isFinite(zoom)) return MIN_ZOOM
  return Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, zoom))
}

/** Computes display viewport dimensions for an aspect ratio fitted inside maxWidth × maxHeight. */
export function viewportDimensions(
  aspect: number,
  maxWidth: number,
  maxHeight: number,
): ViewportSize {
  const safeAspect = Number.isFinite(aspect) && aspect > 0 ? aspect : 1
  if (safeAspect >= maxWidth / maxHeight) {
    return { width: maxWidth, height: Math.max(1, Math.round(maxWidth / safeAspect)) }
  }
  return { width: Math.max(1, Math.round(maxHeight * safeAspect)), height: maxHeight }
}

/** Display dimensions at zoom=1 so the image covers the crop viewport. */
export function coverDimensions(
  imgW: number,
  imgH: number,
  box: number | ViewportSize,
): ViewportSize {
  const { width: boxW, height: boxH } = normalizeViewport(box)
  if (imgW <= 0 || imgH <= 0 || boxW <= 0 || boxH <= 0) return { width: boxW, height: boxH }
  const scale = Math.max(boxW / imgW, boxH / imgH)
  return { width: imgW * scale, height: imgH * scale }
}

/** Keeps pan offsets inside bounds so no empty margin enters the viewport. */
export function clampOffset(
  offsetX: number,
  offsetY: number,
  imgW: number,
  imgH: number,
  box: number | ViewportSize,
  zoom: number,
): { offsetX: number; offsetY: number } {
  const { width: boxW, height: boxH } = normalizeViewport(box)
  const z = clampZoom(zoom)
  const { width, height } = coverDimensions(imgW, imgH, { width: boxW, height: boxH })
  const maxX = Math.max(0, (width * z - boxW) / 2)
  const maxY = Math.max(0, (height * z - boxH) / 2)
  const cx = Math.min(maxX, Math.max(-maxX, Number.isFinite(offsetX) ? offsetX : 0))
  const cy = Math.min(maxY, Math.max(-maxY, Number.isFinite(offsetY) ? offsetY : 0))
  return { offsetX: cx === 0 ? 0 : cx, offsetY: cy === 0 ? 0 : cy }
}

/** Zooms around the center of the crop frame while keeping offsets clamped. */
export function zoomAroundCenter(
  state: CropState,
  nextZoom: number,
  imgW: number,
  imgH: number,
  box: number | ViewportSize,
): CropState {
  const z0 = clampZoom(state.zoom)
  const z1 = clampZoom(nextZoom)
  const ratio = z1 / z0
  const clamped = clampOffset(state.offsetX * ratio, state.offsetY * ratio, imgW, imgH, box, z1)
  return { zoom: z1, ...clamped }
}

/** Natural-image source rectangle corresponding to the crop viewport. */
export function sourceCropRect(
  imgW: number,
  imgH: number,
  box: number | ViewportSize,
  state: CropState,
): CropRect {
  const { width: boxW, height: boxH } = normalizeViewport(box)
  if (imgW <= 0 || imgH <= 0 || boxW <= 0 || boxH <= 0) return { sx: 0, sy: 0, sw: imgW, sh: imgH }
  const z = clampZoom(state.zoom)
  const { width, height } = coverDimensions(imgW, imgH, { width: boxW, height: boxH })
  const clamped = clampOffset(
    state.offsetX,
    state.offsetY,
    imgW,
    imgH,
    { width: boxW, height: boxH },
    z,
  )
  const scaledW = width * z
  const scaledH = height * z
  const imgLeft = (boxW - scaledW) / 2 + clamped.offsetX
  const imgTop = (boxH - scaledH) / 2 + clamped.offsetY
  const scaleX = imgW / scaledW
  const scaleY = imgH / scaledH
  const sx = Math.max(0, -imgLeft * scaleX)
  const sy = Math.max(0, -imgTop * scaleY)
  const sw = Math.min(imgW - sx, boxW * scaleX)
  const sh = Math.min(imgH - sy, boxH * scaleY)
  return { sx, sy, sw, sh }
}

/** Percentage CSS positioning matching sourceCropRect for any viewport of the same aspect ratio. */
export function cropImageStyle(
  imgW: number,
  imgH: number,
  box: number | ViewportSize,
  state: CropState,
): { width: string; height: string; left: string; top: string } {
  const { width: boxW, height: boxH } = normalizeViewport(box)
  const z = clampZoom(state.zoom)
  const { width, height } = coverDimensions(imgW, imgH, { width: boxW, height: boxH })
  const clamped = clampOffset(
    state.offsetX,
    state.offsetY,
    imgW,
    imgH,
    { width: boxW, height: boxH },
    z,
  )
  const scaledW = width * z
  const scaledH = height * z
  const left = (boxW - scaledW) / 2 + clamped.offsetX
  const top = (boxH - scaledH) / 2 + clamped.offsetY
  return {
    width: `${(scaledW / boxW) * 100}%`,
    height: `${(scaledH / boxH) * 100}%`,
    left: `${(left / boxW) * 100}%`,
    top: `${(top / boxH) * 100}%`,
  }
}

/** Computes target exported pixel dimensions for a crop rectangle and export options. */
export function targetOutputDimensions(
  rect: CropRect,
  opts: Pick<ExportOptions, 'outputSize' | 'maxWidth' | 'maxHeight'>,
): OutputSize {
  if (opts.outputSize && !opts.maxWidth && !opts.maxHeight) {
    return { width: opts.outputSize, height: opts.outputSize }
  }
  const sw = Math.max(1, rect.sw)
  const sh = Math.max(1, rect.sh)
  const maxW = opts.maxWidth ?? opts.outputSize ?? 2560
  const maxH = opts.maxHeight ?? opts.outputSize ?? 1440
  const scale = Math.min(1, maxW / sw, maxH / sh)
  return {
    width: Math.max(1, Math.round(sw * scale)),
    height: Math.max(1, Math.round(sh * scale)),
  }
}

/** Extracts intrinsic SVG dimensions from viewBox or width/height when naturalWidth is 0. */
export function parseSvgDimensions(svgText: string): ViewportSize | null {
  const tag = svgText.match(/<svg\b[^>]*>/i)?.[0]
  if (!tag) return null
  const viewBox = tag.match(/\bviewBox\s*=\s*["']([^"']+)["']/i)?.[1]
  if (viewBox) {
    const parts = viewBox
      .trim()
      .split(/[\s,]+/)
      .map(Number)
    if (parts.length === 4 && Number.isFinite(parts[2]) && Number.isFinite(parts[3])) {
      if (parts[2]! > 0 && parts[3]! > 0) return { width: parts[2]!, height: parts[3]! }
    }
  }
  const width = Number.parseFloat(tag.match(/\bwidth\s*=\s*["']([\d.]+)/i)?.[1] ?? '')
  const height = Number.parseFloat(tag.match(/\bheight\s*=\s*["']([\d.]+)/i)?.[1] ?? '')
  if (Number.isFinite(width) && Number.isFinite(height) && width > 0 && height > 0) {
    return { width, height }
  }
  return null
}

/** Human-readable binary byte size (B, KiB, MiB). */
export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return '0 B'
  if (bytes < 1024) return `${Math.round(bytes)} B`
  if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KiB`
  return `${(bytes / (1024 * 1024)).toFixed(2)} MiB`
}

/**
 * Iteratively encodes and, if needed, steps down quality and dimensions until
 * the blob fits within maxBytes. Maximizes resolution first and quality second.
 */
export async function compressCanvasToBudget(
  encode: ImageEncoder,
  initialWidth: number,
  initialHeight: number,
  maxBytes: number,
  preferLossless: boolean,
): Promise<CompressedResult> {
  if (preferLossless) {
    const png = await encode(initialWidth, initialHeight, 'image/png')
    if (png && png.size <= maxBytes) {
      return { blob: png, width: initialWidth, height: initialHeight, type: 'image/png' }
    }
  }

  const scales = preferLossless
    ? [1, 0.75, 0.5, 0.35, 0.25]
    : [1, 0.85, 0.75, 0.6, 0.5, 0.35, 0.25, 0.15]
  let webpSupported = true

  for (const scale of scales) {
    const width = Math.max(1, Math.round(initialWidth * scale))
    const height = Math.max(1, Math.round(initialHeight * scale))
    const keepSharp = !preferLossless && scale >= 0.75
    const webpQualities = keepSharp ? [0.92, 0.86, 0.8, 0.72] : [0.9, 0.8, 0.7, 0.6, 0.5, 0.4]
    const jpegQualities = keepSharp ? [0.9, 0.82, 0.74] : [0.88, 0.76, 0.65, 0.52, 0.4]

    if (webpSupported) {
      for (const quality of webpQualities) {
        const webp = await encode(width, height, 'image/webp', quality)
        if (!webp || webp.type !== 'image/webp') {
          webpSupported = false
          break
        }
        if (webp.size <= maxBytes) {
          return { blob: webp, width, height, type: 'image/webp' }
        }
      }
    }

    for (const quality of jpegQualities) {
      const jpeg = await encode(width, height, 'image/jpeg', quality)
      if (jpeg && jpeg.size <= maxBytes) {
        return { blob: jpeg, width, height, type: 'image/jpeg' }
      }
    }
  }

  throw new Error('Encoded image exceeds size limit')
}

function canvasToBlob(
  canvas: HTMLCanvasElement,
  type: EncodedImageType,
  quality?: number,
): Promise<Blob | null> {
  return new Promise((resolve) => canvas.toBlob((blob) => resolve(blob), type, quality))
}

function drawCrop(
  image: HTMLImageElement,
  rect: CropRect,
  width: number,
  height: number,
  fill?: string,
): HTMLCanvasElement {
  const canvas = document.createElement('canvas')
  canvas.width = width
  canvas.height = height
  const ctx = canvas.getContext('2d')
  if (!ctx) throw new Error('Canvas 2D context unavailable')
  if (fill) {
    ctx.fillStyle = fill
    ctx.fillRect(0, 0, width, height)
  }
  ctx.imageSmoothingEnabled = true
  ctx.imageSmoothingQuality = 'high'
  ctx.drawImage(image, rect.sx, rect.sy, rect.sw, rect.sh, 0, 0, width, height)
  return canvas
}

const EXT_FOR_TYPE: Record<EncodedImageType, string> = {
  'image/png': 'png',
  'image/webp': 'webp',
  'image/jpeg': 'jpg',
}

/** Crops and compresses the image to guarantee the exported File fits within maxBytes. */
export async function exportCroppedImage(
  image: HTMLImageElement,
  state: CropState,
  box: number | ViewportSize,
  options: ExportOptions = {},
): Promise<ExportedImage> {
  const naturalW = image.naturalWidth || 512
  const naturalH = image.naturalHeight || 512
  const rect = sourceCropRect(naturalW, naturalH, box, state)
  const target = targetOutputDimensions(rect, options)
  const maxBytes = options.maxBytes ?? 512 * 1024
  const preferLossless = options.preferLossless ?? true
  const stem = options.filename ?? 'image'

  // Reuse rendered canvases per (width, height, fill) while stepping quality.
  const cache = new Map<string, HTMLCanvasElement>()
  const encode: ImageEncoder = (width, height, type, quality) => {
    const fill = type === 'image/jpeg' ? '#ffffff' : ''
    const key = `${width}x${height}:${fill}`
    let canvas = cache.get(key)
    if (!canvas) {
      canvas = drawCrop(image, rect, width, height, fill || undefined)
      cache.set(key, canvas)
    }
    return canvasToBlob(canvas, type, quality)
  }

  const compressed = await compressCanvasToBudget(
    encode,
    target.width,
    target.height,
    maxBytes,
    preferLossless,
  )
  const ext = EXT_FOR_TYPE[compressed.type]
  return {
    file: new File([compressed.blob], `${stem}.${ext}`, { type: compressed.type }),
    width: compressed.width,
    height: compressed.height,
  }
}
