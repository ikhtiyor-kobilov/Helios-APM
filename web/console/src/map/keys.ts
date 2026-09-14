/*
 * The keyboard's way around the map.
 *
 * The map is a WebGL canvas with pointer handlers on it and nothing else, so
 * until this existed there was no way to select a node without a mouse: the
 * surface took no focus, answered no keys, and the graph was the one view in
 * the console a keyboard could not reach a single thing in. The detail panel
 * beside it — which is where the numbers and the links actually are — was
 * therefore unreachable too.
 *
 * A graph has no natural reading order, so this uses the one order that is
 * already stable and already on screen: the order the API returned the nodes
 * in, which is what `model.order` holds and what the labels are drawn from.
 * Arrow keys step along it, Home and End go to its ends, Escape lets go. It is
 * not spatial navigation — "the node up and to the left" is not a thing a
 * force layout can promise from one frame to the next, because the layout is
 * still settling while it is being read.
 */

export type MapKeyAction =
  | { kind: 'select'; name: string }
  | { kind: 'clear' }
  | { kind: 'fit' }
  | null

/** What a key press means, given the node order and what is selected.
 *
 *  Split out of the canvas because the canvas cannot be rendered in a test —
 *  jsdom has no WebGL2 context, so the component falls back to its unsupported
 *  notice and the handler is never reachable. */
export function mapKeyAction(
  key: string,
  order: readonly string[],
  selected: string | null,
): MapKeyAction {
  if (order.length === 0) return null

  const at = selected === null ? -1 : order.indexOf(selected)

  switch (key) {
    case 'ArrowRight':
    case 'ArrowDown':
      // From nothing, the first step lands on the first node rather than on
      // whatever the previous selection was: arriving at the map and pressing
      // an arrow should start at the beginning.
      return { kind: 'select', name: order[wrap(at + 1, order.length)]! }
    case 'ArrowLeft':
    case 'ArrowUp':
      // And backwards from nothing is the last one, so both directions reach
      // the graph in one press.
      return { kind: 'select', name: order[wrap(at < 0 ? -1 : at - 1, order.length)]! }
    case 'Home':
      return { kind: 'select', name: order[0]! }
    case 'End':
      return { kind: 'select', name: order[order.length - 1]! }
    case 'Escape':
      return selected === null ? null : { kind: 'clear' }
    case 'f':
    case 'F':
      // The same thing the Fit button does. A keyboard selection moves the
      // camera to the node, so the way back to the whole graph has to be on
      // the keyboard too.
      return { kind: 'fit' }
    default:
      return null
  }
}

/** Wraps an index into the list, so stepping past either end comes round
 *  rather than stopping. A graph has no first or last node in any meaningful
 *  sense, so refusing to move at an arbitrary edge would only be confusing. */
function wrap(index: number, length: number): number {
  return ((index % length) + length) % length
}
