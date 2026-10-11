/**
 * Opening a file or folder: double-click on a PC, double-tap on a phone.
 *
 * One gesture reaches the app twice. A double click's second `click` carries
 * `detail === 2` and the browser then fires `dblclick` a few milliseconds
 * later, and on a touch screen the tap timer and `dblclick` can both match.
 * Everything that opens an item goes through `createActivator`, which drops
 * the repeat belonging to the same gesture (it used to open the preview twice
 * and start two downloads for files with no preview).
 *
 * The events of one gesture share almost the same timestamp, so that is what
 * tells them apart: a plain time window would also have swallowed a real
 * second gesture, such as reopening a file right after closing it.
 */
const SAME_GESTURE_MS = 80

export function createActivator(open: () => void, sameGestureMs = SAME_GESTURE_MS): (stamp?: number) => void {
  let last = Number.NEGATIVE_INFINITY
  return (stamp: number = now()) => {
    if (stamp - last < sameGestureMs) return
    last = stamp
    open()
  }
}

/**
 * Tracks the taps/clicks on one item and reports whether this one completes a
 * double tap. Each item has its own detector, so only two taps on the same
 * file or folder count.
 *
 * The event's own `detail` counter is deliberately ignored: browsers keep
 * counting clicks across different elements, so right after closing a dialog
 * or a menu the next single tap arrives as `detail` 2 or 3 and a file would
 * open without being asked for. A PC's double click still works without it,
 * because the browser's `dblclick` is handled as well.
 */
export function createDoubleTapDetector(maxGapMs = 350): (e: { timeStamp?: number }) => boolean {
  let last = 0
  return (e) => {
    const stamp = e.timeStamp ?? now()
    const isDouble = last > 0 && stamp - last < maxGapMs
    last = isDouble ? 0 : stamp
    return isDouble
  }
}

function now(): number {
  return typeof performance !== 'undefined' ? performance.now() : Date.now()
}
