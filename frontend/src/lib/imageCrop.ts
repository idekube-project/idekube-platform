export const MIN_ZOOM = 1
export const MAX_ZOOM = 4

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

export const DEFAULT_CROP: CropState = { zoom: 1, offsetX: 0, offsetY: 0 }

export function clampZoom(zoom: number): number {
  if (!Number.isFinite(zoom)) return MIN_ZOOM
  return Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, zoom))
}

/** Display dimensions at zoom=1 so the image covers a square boxSize viewport. */
export function coverDimensions(
  imgW: number,
  imgH: number,
  boxSize: number,
): { width: number; height: number } {
  if (imgW <= 0 || imgH <= 0 || boxSize <= 0) return { width: boxSize, height: boxSize }
  const scale = Math.max(boxSize / imgW, boxSize / imgH)
  return { width: imgW * scale, height: imgH * scale }
}

/** Keeps the pan offsets inside bounds so no empty margin enters the square viewport. */
export function clampOffset(
  offsetX: number,
  offsetY: number,
  imgW: number,
  imgH: number,
  boxSize: number,
  zoom: number,
): { offsetX: number; offsetY: number } {
  const z = clampZoom(zoom)
  const { width, height } = coverDimensions(imgW, imgH, boxSize)
  const maxX = Math.max(0, (width * z - boxSize) / 2)
  const maxY = Math.max(0, (height * z - boxSize) / 2)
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
  boxSize: number,
): CropState {
  const z0 = clampZoom(state.zoom)
  const z1 = clampZoom(nextZoom)
  const ratio = z1 / z0
  const clamped = clampOffset(state.offsetX * ratio, state.offsetY * ratio, imgW, imgH, boxSize, z1)
  return { zoom: z1, ...clamped }
}

/** Natural-image source rectangle corresponding to the square crop viewport. */
export function sourceCropRect(
  imgW: number,
  imgH: number,
  boxSize: number,
  state: CropState,
): CropRect {
  if (imgW <= 0 || imgH <= 0 || boxSize <= 0) return { sx: 0, sy: 0, sw: imgW, sh: imgH }
  const z = clampZoom(state.zoom)
  const { width, height } = coverDimensions(imgW, imgH, boxSize)
  const clamped = clampOffset(state.offsetX, state.offsetY, imgW, imgH, boxSize, z)
  const scaledW = width * z
  const scaledH = height * z
  const imgLeft = (boxSize - scaledW) / 2 + clamped.offsetX
  const imgTop = (boxSize - scaledH) / 2 + clamped.offsetY
  const scaleX = imgW / scaledW
  const scaleY = imgH / scaledH
  const sx = Math.max(0, -imgLeft * scaleX)
  const sy = Math.max(0, -imgTop * scaleY)
  const sw = Math.min(imgW - sx, boxSize * scaleX)
  const sh = Math.min(imgH - sy, boxSize * scaleY)
  return { sx, sy, sw, sh }
}

/** Percentage CSS positioning matching sourceCropRect for any square container size. */
export function cropImageStyle(
  imgW: number,
  imgH: number,
  boxSize: number,
  state: CropState,
): { width: string; height: string; left: string; top: string } {
  const z = clampZoom(state.zoom)
  const { width, height } = coverDimensions(imgW, imgH, boxSize)
  const clamped = clampOffset(state.offsetX, state.offsetY, imgW, imgH, boxSize, z)
  const scaledW = width * z
  const scaledH = height * z
  const left = (boxSize - scaledW) / 2 + clamped.offsetX
  const top = (boxSize - scaledH) / 2 + clamped.offsetY
  return {
    width: `${(scaledW / boxSize) * 100}%`,
    height: `${(scaledH / boxSize) * 100}%`,
    left: `${(left / boxSize) * 100}%`,
    top: `${(top / boxSize) * 100}%`,
  }
}

function canvasToBlob(
  canvas: HTMLCanvasElement,
  type: string,
  quality?: number,
): Promise<Blob | null> {
  return new Promise((resolve) => canvas.toBlob((blob) => resolve(blob), type, quality))
}

function drawCrop(
  image: HTMLImageElement,
  rect: CropRect,
  size: number,
  fill?: string,
): HTMLCanvasElement {
  const canvas = document.createElement('canvas')
  canvas.width = size
  canvas.height = size
  const ctx = canvas.getContext('2d')
  if (!ctx) throw new Error('Canvas 2D context unavailable')
  if (fill) {
    ctx.fillStyle = fill
    ctx.fillRect(0, 0, size, size)
  }
  ctx.imageSmoothingEnabled = true
  ctx.imageSmoothingQuality = 'high'
  ctx.drawImage(image, rect.sx, rect.sy, rect.sw, rect.sh, 0, 0, size, size)
  return canvas
}

/** Renders the cropped square to a PNG (falling back to WebP/JPEG within maxBytes). */
export async function exportCroppedImage(
  image: HTMLImageElement,
  state: CropState,
  boxSize: number,
  outputSize = 512,
  maxBytes = 512 * 1024,
): Promise<File> {
  const rect = sourceCropRect(image.naturalWidth, image.naturalHeight, boxSize, state)
  const canvas = drawCrop(image, rect, outputSize)

  const png = await canvasToBlob(canvas, 'image/png')
  if (png && png.size <= maxBytes) return new File([png], 'logo.png', { type: 'image/png' })

  for (const quality of [0.92, 0.8, 0.65, 0.5]) {
    const webp = await canvasToBlob(canvas, 'image/webp', quality)
    if (webp && webp.type === 'image/webp' && webp.size <= maxBytes) {
      return new File([webp], 'logo.webp', { type: 'image/webp' })
    }
  }

  const opaque = drawCrop(image, rect, outputSize, '#ffffff')
  for (const quality of [0.88, 0.72, 0.55]) {
    const jpeg = await canvasToBlob(opaque, 'image/jpeg', quality)
    if (jpeg && jpeg.size <= maxBytes) {
      return new File([jpeg], 'logo.jpg', { type: 'image/jpeg' })
    }
  }

  const smaller = drawCrop(image, rect, Math.min(256, outputSize))
  const fallback = await canvasToBlob(smaller, 'image/png')
  if (!fallback) throw new Error('Failed to encode image')
  return new File([fallback], 'logo.png', { type: 'image/png' })
}
