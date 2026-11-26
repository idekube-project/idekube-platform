import { describe, expect, test } from 'vitest'
import {
  DEFAULT_CROP,
  MAX_ZOOM,
  MIN_ZOOM,
  clampOffset,
  clampZoom,
  compressCanvasToBudget,
  coverDimensions,
  cropImageStyle,
  formatBytes,
  parseSvgDimensions,
  sourceCropRect,
  targetOutputDimensions,
  viewportDimensions,
  zoomAroundCenter,
  type ImageEncoder,
} from './imageCrop'

describe('imageCrop', () => {
  test('clampZoom bounds values to [MIN_ZOOM, MAX_ZOOM]', () => {
    expect(clampZoom(0.5)).toBe(MIN_ZOOM)
    expect(clampZoom(2.5)).toBe(2.5)
    expect(clampZoom(10)).toBe(MAX_ZOOM)
    expect(clampZoom(Number.NaN)).toBe(MIN_ZOOM)
  })

  test('viewportDimensions fits any aspect ratio inside max bounds', () => {
    expect(viewportDimensions(1, 256, 256)).toEqual({ width: 256, height: 256 })
    expect(viewportDimensions(16 / 9, 448, 252)).toEqual({ width: 448, height: 252 })
    expect(viewportDimensions(4 / 3, 448, 252)).toEqual({ width: 336, height: 252 })
    expect(viewportDimensions(0.5, 448, 252)).toEqual({ width: 126, height: 252 })
  })

  test('coverDimensions fits the shorter side to square and widescreen viewports', () => {
    expect(coverDimensions(1000, 500, 256)).toEqual({ width: 512, height: 256 })
    expect(coverDimensions(400, 800, 256)).toEqual({ width: 256, height: 512 })
    expect(coverDimensions(300, 300, 256)).toEqual({ width: 256, height: 256 })
    expect(coverDimensions(4000, 3000, { width: 384, height: 216 })).toEqual({
      width: 384,
      height: 288,
    })
  })

  test('clampOffset prevents exposing empty space at any aspect ratio or zoom', () => {
    expect(clampOffset(50, -30, 500, 500, 256, 1)).toEqual({ offsetX: 0, offsetY: 0 })
    expect(clampOffset(200, 40, 1000, 500, 256, 1)).toEqual({ offsetX: 128, offsetY: 0 })
    expect(clampOffset(-200, -40, 1000, 500, 256, 1)).toEqual({ offsetX: -128, offsetY: 0 })
    expect(clampOffset(150, -150, 500, 500, 256, 2)).toEqual({ offsetX: 128, offsetY: -128 })
    // 4:3 image inside 16:9 viewport has vertical pan room (288 - 216)/2 = 36px, 0 horizontal.
    expect(clampOffset(50, 100, 4000, 3000, { width: 384, height: 216 }, 1)).toEqual({
      offsetX: 0,
      offsetY: 36,
    })
  })

  test('sourceCropRect maps centered, panned and widescreen viewports accurately', () => {
    expect(sourceCropRect(1000, 500, 256, DEFAULT_CROP)).toEqual({
      sx: 250,
      sy: 0,
      sw: 500,
      sh: 500,
    })
    expect(sourceCropRect(1000, 500, 256, { zoom: 1, offsetX: 128, offsetY: 0 })).toEqual({
      sx: 0,
      sy: 0,
      sw: 500,
      sh: 500,
    })
    expect(sourceCropRect(1000, 500, 256, { zoom: 1, offsetX: -128, offsetY: 0 })).toEqual({
      sx: 500,
      sy: 0,
      sw: 500,
      sh: 500,
    })
    expect(sourceCropRect(800, 800, 256, { zoom: 2, offsetX: 0, offsetY: 0 })).toEqual({
      sx: 200,
      sy: 200,
      sw: 400,
      sh: 400,
    })
    // 4000x3000 centered in 16:9 viewport (384x216) crops 4000x2250 centered vertically at sy=375.
    expect(sourceCropRect(4000, 3000, { width: 384, height: 216 }, DEFAULT_CROP)).toEqual({
      sx: 0,
      sy: 375,
      sw: 4000,
      sh: 2250,
    })
  })

  test('zoomAroundCenter scales offset proportionally and clamps when zooming out', () => {
    const zoomedIn = zoomAroundCenter({ zoom: 2, offsetX: 40, offsetY: -20 }, 4, 500, 500, 256)
    expect(zoomedIn).toEqual({ zoom: 4, offsetX: 80, offsetY: -40 })

    const zoomedOut = zoomAroundCenter({ zoom: 2, offsetX: 128, offsetY: 128 }, 1, 500, 500, 256)
    expect(zoomedOut).toEqual({ zoom: 1, offsetX: 0, offsetY: 0 })
  })

  test('cropImageStyle outputs percentage dimensions matching the crop viewport', () => {
    expect(cropImageStyle(1000, 500, 256, DEFAULT_CROP)).toEqual({
      width: '200%',
      height: '100%',
      left: '-50%',
      top: '0%',
    })
    expect(cropImageStyle(500, 500, 256, { zoom: 2, offsetX: 0, offsetY: 0 })).toEqual({
      width: '200%',
      height: '200%',
      left: '-50%',
      top: '-50%',
    })
  })

  test('targetOutputDimensions preserves fixed square for logos and bounds backdrops without upscaling', () => {
    expect(targetOutputDimensions({ sx: 0, sy: 0, sw: 128, sh: 128 }, { outputSize: 512 })).toEqual(
      { width: 512, height: 512 },
    )
    expect(
      targetOutputDimensions(
        { sx: 0, sy: 0, sw: 6000, sh: 3375 },
        { maxWidth: 2560, maxHeight: 1440 },
      ),
    ).toEqual({ width: 2560, height: 1440 })
    // Never upscales a 1920x1080 wallpaper.
    expect(
      targetOutputDimensions(
        { sx: 0, sy: 0, sw: 1920, sh: 1080 },
        { maxWidth: 2560, maxHeight: 1440 },
      ),
    ).toEqual({ width: 1920, height: 1080 })
  })

  test('parseSvgDimensions extracts viewBox and width/height fallbacks', () => {
    expect(parseSvgDimensions('<svg viewBox="0 0 200 100"></svg>')).toEqual({
      width: 200,
      height: 100,
    })
    expect(parseSvgDimensions('<svg width="64px" height="32px"></svg>')).toEqual({
      width: 64,
      height: 32,
    })
    expect(parseSvgDimensions('<svg></svg>')).toBeNull()
  })

  test('formatBytes formats binary units cleanly', () => {
    expect(formatBytes(512)).toBe('512 B')
    expect(formatBytes(256 * 1024)).toBe('256 KiB')
    expect(formatBytes(4.5 * 1024 * 1024)).toBe('4.50 MiB')
  })

  test('compressCanvasToBudget steps WebP quality, falls back to JPEG, and steps down dimensions to stay under budget', async () => {
    const budget = 4 * 1024 * 1024
    const makeBlob = (bytes: number, type: string) => new Blob([new Uint8Array(bytes)], { type })

    // 1. High-res backdrop fits after stepping WebP quality.
    const webpEncoder: ImageEncoder = async (w, h, type, quality = 1) => {
      const size = Math.round(w * h * quality * 1.4)
      return makeBlob(size, type)
    }
    const webpRes = await compressCanvasToBudget(webpEncoder, 2560, 1440, budget, false)
    expect(webpRes.type).toBe('image/webp')
    expect(webpRes.blob.size).toBeLessThanOrEqual(budget)
    expect(webpRes.width).toBe(2560)
    expect(webpRes.height).toBe(1440)

    // 2. Browser without WebP canvas encoding (returns image/png instead) falls back cleanly to JPEG.
    const jpegFallbackEncoder: ImageEncoder = async (w, h, type, quality = 1) => {
      if (type === 'image/webp') return makeBlob(100, 'image/png')
      return makeBlob(Math.round(w * h * quality * 0.8), type)
    }
    const jpegRes = await compressCanvasToBudget(jpegFallbackEncoder, 2560, 1440, budget, false)
    expect(jpegRes.type).toBe('image/jpeg')
    expect(jpegRes.blob.size).toBeLessThanOrEqual(budget)

    // 3. Extremely dense image that exceeds 4 MiB at full 2560x1440 automatically scales down dimensions.
    const denseEncoder: ImageEncoder = async (w, h, type, quality = 1) => {
      const size = Math.round(w * h * quality * 2.5)
      return makeBlob(size, type)
    }
    const scaledRes = await compressCanvasToBudget(denseEncoder, 2560, 1440, budget, false)
    expect(scaledRes.blob.size).toBeLessThanOrEqual(budget)
    expect(scaledRes.width).toBeLessThan(2560)

    // 4. Lossless logo mode picks PNG when it fits.
    const pngLogoEncoder: ImageEncoder = async (_w, _h, type) => makeBlob(80 * 1024, type)
    const pngRes = await compressCanvasToBudget(pngLogoEncoder, 512, 512, 512 * 1024, true)
    expect(pngRes.type).toBe('image/png')
    expect(pngRes.width).toBe(512)
  })
})
