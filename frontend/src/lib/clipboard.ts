function activeDialog(): HTMLElement | null {
  if (typeof document === 'undefined') return null
  const dialogs = document.querySelectorAll<HTMLElement>('[role="dialog"], [role="alertdialog"]')
  return dialogs[dialogs.length - 1] ?? null
}

function copyWithTextarea(text: string, container?: HTMLElement | null): boolean {
  if (typeof document === 'undefined') return false
  // Mount inside the active dialog (or explicit container) so focus traps such
  // as Reka UI's Dialog FocusScope do not block textarea.select() on plain HTTP.
  const host = (container?.isConnected ? container : null) ?? activeDialog() ?? document.body
  if (!host) return false

  const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null
  const textarea = document.createElement('textarea')
  textarea.value = text
  textarea.setAttribute('readonly', '')
  textarea.setAttribute('aria-hidden', 'true')
  textarea.tabIndex = -1
  Object.assign(textarea.style, {
    position: 'fixed',
    top: '0',
    left: '0',
    width: '1px',
    height: '1px',
    padding: '0',
    border: '0',
    opacity: '0',
    pointerEvents: 'none',
    fontSize: '16px',
  })

  host.appendChild(textarea)
  try {
    textarea.focus({ preventScroll: true })
    textarea.select()
    textarea.setSelectionRange(0, text.length)
    return typeof document.execCommand === 'function' && document.execCommand('copy') === true
  } catch {
    return false
  } finally {
    textarea.remove()
    if (previous?.isConnected) previous.focus({ preventScroll: true })
  }
}

/**
 * Copies text to the clipboard, using the async Clipboard API in secure
 * contexts and falling back to a dialog-safe temporary textarea on plain HTTP.
 * Returns true only when the copy actually succeeded.
 */
export async function copyText(text: string, container?: HTMLElement | null): Promise<boolean> {
  if (
    typeof window !== 'undefined' &&
    window.isSecureContext &&
    typeof navigator !== 'undefined' &&
    typeof navigator.clipboard?.writeText === 'function'
  ) {
    try {
      await navigator.clipboard.writeText(text)
      return true
    } catch {
      // Fall through to execCommand (e.g. clipboard-write denied or cross-origin iframe).
    }
  }
  return copyWithTextarea(text, container)
}

/** Triggers a browser download of a UTF-8 text file. */
export function downloadText(filename: string, content: string): void {
  const blob = new Blob([content], { type: 'text/plain;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = filename
  link.style.display = 'none'
  document.body.appendChild(link)
  try {
    link.click()
  } finally {
    link.remove()
    URL.revokeObjectURL(url)
  }
}
