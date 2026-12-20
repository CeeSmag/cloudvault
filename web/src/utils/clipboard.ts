/**
 * Copy text to the clipboard.
 *
 * `navigator.clipboard` only exists in a secure context, and CloudVault is
 * normally reached over plain HTTP on the LAN (http://192.0.2.x:8080), where
 * the whole API is missing — reading `.writeText` there threw and the Copy
 * buttons did nothing. The old `execCommand('copy')` path still works on
 * every browser, so it is used whenever the modern one is unavailable or
 * refuses (for example when the document is not focused).
 */
export async function copyText(text: string): Promise<boolean> {
  if (!text) return false
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text)
      return true
    }
  } catch {
    // fall through to the textarea trick
  }
  return legacyCopy(text)
}

function legacyCopy(text: string): boolean {
  let area: HTMLTextAreaElement | null = null
  try {
    area = document.createElement('textarea')
    area.value = text
    // Off-screen but still selectable (display:none would not be).
    area.setAttribute('readonly', '')
    area.style.position = 'fixed'
    area.style.top = '-1000px'
    area.style.opacity = '0'
    document.body.appendChild(area)
    area.select()
    area.setSelectionRange(0, text.length)
    return document.execCommand?.('copy') ?? false
  } catch {
    return false
  } finally {
    area?.remove()
  }
}
