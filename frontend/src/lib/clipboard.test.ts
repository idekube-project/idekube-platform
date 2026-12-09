// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { copyText, downloadText } from './clipboard'

function setSecureContext(value: boolean) {
  Object.defineProperty(window, 'isSecureContext', {
    value,
    configurable: true,
    writable: true,
  })
}

function setClipboard(writeText: ((text: string) => Promise<void>) | undefined) {
  Object.defineProperty(navigator, 'clipboard', {
    value: writeText ? { writeText } : undefined,
    configurable: true,
    writable: true,
  })
}

describe('copyText', () => {
  const originalExecCommand = document.execCommand

  beforeEach(() => {
    document.body.innerHTML = ''
    setSecureContext(false)
    setClipboard(undefined)
    document.execCommand = vi.fn(() => true)
  })

  afterEach(() => {
    document.body.innerHTML = ''
    document.execCommand = originalExecCommand
    vi.restoreAllMocks()
  })

  test('uses navigator.clipboard.writeText in a secure context', async () => {
    setSecureContext(true)
    const writeText = vi.fn().mockResolvedValue(undefined)
    setClipboard(writeText)

    expect(await copyText('secret-token')).toBe(true)
    expect(writeText).toHaveBeenCalledWith('secret-token')
    expect(document.execCommand).not.toHaveBeenCalled()
  })

  test('falls back to textarea inside container when clipboard API rejects', async () => {
    setSecureContext(true)
    setClipboard(vi.fn().mockRejectedValue(new DOMException('Denied', 'NotAllowedError')))

    const container = document.createElement('div')
    document.body.appendChild(container)
    let parentDuringCopy: Node | null = null
    let valueDuringCopy = ''
    document.execCommand = vi.fn(() => {
      const ta = container.querySelector('textarea')
      parentDuringCopy = ta?.parentNode ?? null
      valueDuringCopy = ta?.value ?? ''
      return true
    })

    expect(await copyText('fallback-value', container)).toBe(true)
    expect(parentDuringCopy).toBe(container)
    expect(valueDuringCopy).toBe('fallback-value')
    expect(container.querySelector('textarea')).toBeNull()
  })

  test('mounts fallback textarea inside the topmost open dialog on plain HTTP', async () => {
    setSecureContext(false)
    const outer = document.createElement('div')
    outer.setAttribute('role', 'dialog')
    const inner = document.createElement('div')
    inner.setAttribute('role', 'dialog')
    document.body.append(outer, inner)

    let mountedInInner = false
    document.execCommand = vi.fn(() => {
      mountedInInner = inner.querySelector('textarea')?.value === 'otp-secret'
      return true
    })

    expect(await copyText('otp-secret')).toBe(true)
    expect(mountedInInner).toBe(true)
    expect(inner.querySelector('textarea')).toBeNull()
    expect(document.body.querySelector('textarea')).toBeNull()
  })

  test('restores focus to the previously active element after fallback copy', async () => {
    const trigger = document.createElement('button')
    document.body.appendChild(trigger)
    trigger.focus()
    expect(document.activeElement).toBe(trigger)

    expect(await copyText('hello')).toBe(true)
    expect(document.activeElement).toBe(trigger)
  })

  test('returns false instead of lying when execCommand returns false', async () => {
    document.execCommand = vi.fn(() => false)

    expect(await copyText('cannot-copy')).toBe(false)
    expect(document.body.querySelector('textarea')).toBeNull()
  })

  test('returns false when execCommand throws', async () => {
    document.execCommand = vi.fn(() => {
      throw new Error('blocked')
    })

    expect(await copyText('blocked-copy')).toBe(false)
    expect(document.body.querySelector('textarea')).toBeNull()
  })
})

describe('downloadText', () => {
  test('creates a blob download link, clicks it, and revokes the object URL', () => {
    const createObjectURL = vi.fn(() => 'blob:mock-url')
    const revokeObjectURL = vi.fn()
    vi.stubGlobal('URL', { createObjectURL, revokeObjectURL })

    const clicked: { download: string; href: string }[] = []
    const origClick = HTMLAnchorElement.prototype.click
    HTMLAnchorElement.prototype.click = function (this: HTMLAnchorElement) {
      clicked.push({ download: this.download, href: this.href })
    }

    try {
      downloadText('codes.txt', 'abc-123\n')
      expect(createObjectURL).toHaveBeenCalledTimes(1)
      expect(clicked).toEqual([{ download: 'codes.txt', href: 'blob:mock-url' }])
      expect(revokeObjectURL).toHaveBeenCalledWith('blob:mock-url')
      expect(document.body.querySelector('a')).toBeNull()
    } finally {
      HTMLAnchorElement.prototype.click = origClick
      vi.unstubAllGlobals()
    }
  })
})
