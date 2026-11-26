import { describe, expect, test } from 'vitest'
import {
  DEFAULT_CROP,
  MAX_ZOOM,
  MIN_ZOOM,
  clampOffset,
  clampZoom,
  coverDimensions,
  cropImageStyle,
  sourceCropRect,
  zoomAroundCenter,
} from './imageCrop'

describe('imageCrop', () => {
  test('clampZoom bounds values to [MIN_ZOOM, MAX_ZOOM]', () => {
    expect(clampZoom(0.5)).toBe(MIN_ZOOM)
    expect(clampZoom(2.5)).toBe(2.5)
    expect(clampZoom(10)).toBe(MAX_ZOOM)
    expect(clampZoom(Number.NaN)).toBe(MIN_ZOOM)
  })

  test('coverDimensions fits the shorter side to the square viewport', () => {
    expect(coverDimensions(1000, 500, 256)).toEqual({ width: 512, height: 256 })
    expect(coverDimensions(400, 800, 256)).toEqual({ width: 256, height: 512 })
    expect(coverDimensions(300, 300, 256)).toEqual({ width: 256, height: 256 })
  })

  test('clampOffset prevents exposing empty space at any aspect ratio or zoom', () => {
    // Square image at 1x has zero pan room.
    expect(clampOffset(50, -30, 500, 500, 256, 1)).toEqual({ offsetX: 0, offsetY: 0 })
    // Landscape 2:1 at 1x has (512 - 256)/2 = 128px horizontal pan room, 0 vertical.
    expect(clampOffset(200, 40, 1000, 500, 256, 1)).toEqual({ offsetX: 128, offsetY: 0 })
    expect(clampOffset(-200, -40, 1000, 500, 256, 1)).toEqual({ offsetX: -128, offsetY: 0 })
    // Square image at 2x has (512 - 256)/2 = 128px in both axes.
    expect(clampOffset(150, -150, 500, 500, 256, 2)).toEqual({ offsetX: 128, offsetY: -128 })
  })

  test('sourceCropRect maps centered and panned viewports accurately', () => {
    // Centered landscape 1000x500 at 1x crops center 500x500 square.
    expect(sourceCropRect(1000, 500, 256, DEFAULT_CROP)).toEqual({
      sx: 250,
      sy: 0,
      sw: 500,
      sh: 500,
    })
    // Panning fully right (+128) shows the leftmost 500x500 square.
    expect(sourceCropRect(1000, 500, 256, { zoom: 1, offsetX: 128, offsetY: 0 })).toEqual({
      sx: 0,
      sy: 0,
      sw: 500,
      sh: 500,
    })
    // Panning fully left (-128) shows the rightmost 500x500 square.
    expect(sourceCropRect(1000, 500, 256, { zoom: 1, offsetX: -128, offsetY: 0 })).toEqual({
      sx: 500,
      sy: 0,
      sw: 500,
      sh: 500,
    })
    // Square 800x800 zoomed 2x centered crops center 400x400.
    expect(sourceCropRect(800, 800, 256, { zoom: 2, offsetX: 0, offsetY: 0 })).toEqual({
      sx: 200,
      sy: 200,
      sw: 400,
      sh: 400,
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
})
