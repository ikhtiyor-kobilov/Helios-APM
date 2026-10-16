/*
 * Copying to the clipboard, over plain HTTP too.
 *
 * navigator.clipboard exists only in a secure context — HTTPS or localhost.
 * HELIOS is most often opened as http://<server-ip>:8081, where the property
 * is simply undefined, so `navigator.clipboard?.writeText(...)` did nothing
 * and said nothing: every copy button in the console looked broken. The old
 * execCommand('copy') path is deprecated but still works everywhere the async
 * API does not, so it is the fallback rather than an error.
 */

export async function copyText(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text)
      return true
    }
  } catch {
    // Refused (permissions, an unfocused document): try the old way.
  }
  return legacyCopy(text)
}

function legacyCopy(text: string): boolean {
  const area = document.createElement('textarea')
  area.value = text
  area.setAttribute('readonly', '')
  // Off-screen but still selectable: display:none or visibility:hidden would
  // make the selection empty.
  area.style.position = 'fixed'
  area.style.top = '-1000px'
  area.style.opacity = '0'
  document.body.appendChild(area)
  // Whatever the reader had selected comes back afterwards.
  const selection = document.getSelection()
  const previous = selection && selection.rangeCount > 0 ? selection.getRangeAt(0) : null
  area.select()
  let ok = false
  try {
    ok = document.execCommand('copy')
  } catch {
    ok = false
  }
  area.remove()
  if (previous && selection) {
    selection.removeAllRanges()
    selection.addRange(previous)
  }
  return ok
}
