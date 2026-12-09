# Flow map: a classic APM look, movable tiers

Status: approved 2026-12-09 (owner: "exactly like a classic APM, the whole flow map algorithm").

## Why

The flow map already follows a classic APM's anatomy (tiers as circles ringed by
node health, backends by technology, calls a minute and response time on every
line, requests moving along the lines). The owner wants it to look like the
"modern" mockup they picked: closer to the classic APM application flow
map, but cleaner and alive. They also want what a classic APM lets an operator do
with the map — move a tier by hand, keep it where it was put, and go back to
the automatic arrangement — and a map that never piles tiers or labels on top
of each other as the estate grows.

## Goals

1. **Look (the mockup).**
   - A tier is a larger disc with a thick health ring; inside it the number of
     nodes the tier runs, large, with "noda" under it. When the node count is
     unknown the technology icon stays inside, as today.
   - The technology moves to a small round badge on the ring's lower left.
   - Name under the circle. Backends keep their technology icon (no ring).
   - A soft shadow under each tier, in both themes.
   - Lines are straight, circle to circle, with the arrowhead at the callee
     (a classic APM draws straight lines). When two tiers call each other the
     two lines bow apart slightly so both stay visible.
   - Line labels stay one line (calls a minute · time · errors) — a three-line
     label was tried before and stacked labels on each other — but lose the
     box: plain figures with a halo in the background colour, calls in the
     map's number colour, errors red.
2. **Motion.** Keep what moves today (requests along the lines, red ones for
   failures, a failing tier breathing). Add: when tiers change place — the
   automatic arrangement, a tier dropped, a new service appearing — they glide
   to the new place instead of jumping, and the requests follow the lines.
   All of it stops for `prefers-reduced-motion` and while the tab is hidden.
3. **Movable tiers.** Pressing on a tier and dragging moves the tier (pressing
   on empty space still pans). Its place is kept for that map (application and
   environment) in the browser and reused on the next visit. A toolbar button,
   "Avtomatik joylash", forgets the hand-made places and arranges the map
   again. A click without movement still selects, as today.
4. **Nothing on top of anything.** The automatic arrangement ends with an
   overlap-removal pass, so no two tiers' slots (circle plus name) touch. A dropped tier snaps to a grid and, if its slot is taken, moves to
   the nearest free one. A service that was not on the map when tiers were
   moved gets its automatic place, moved to the nearest free slot if a
   hand-placed tier holds it. Line labels keep using placement.ts. Past 120
   nodes the map still groups by application (cluster.ts).

## Non-goals

- Other automatic arrangements (vertical, circular): the owner chose movable
  tiers only.
- Places stored on the server or shared between people: per browser only.
- A list view of the map, saved custom maps, filters beyond today's.

## Anti-goals

- Tiers jumping on a refresh: places depend on the shape of the map and on
  what the reader moved, never on the numbers.
- A drag that can leave two tiers on top of each other.
- The SVG painter (no WebGL) drawing a different map from the WebGL one.
- A thousand-node estate getting slow: a drag repaints at most once a frame.

## Constraints

- Words on the map stay DOM (labels.tsx); WebGL paints shapes only.
- Uzbek copy in spoken Uzbek; en/ru/uz keys together.
- Only measured figures on the map; nothing invented when a figure is missing.

## Approaches considered

The owner asked for the whole flow map algorithm to work as a classic APM's
does. a classic APM arranges a flow map organically — tiers spread around what
they call, straight lines, as few crossings as it can — keeps the arrangement
it made or the reader made, and arranges again only when asked ("auto-arrange")
or for a tier it has not placed before.

1. **Organic arrangement, kept until asked (chosen).** Start every tier at its
   place in the left-to-right layered layout (so requests still read left to
   right), then let connected tiers pull together and all tiers push apart for
   a fixed number of steps, from a fixed start: the same map gives the same
   arrangement on every load. A pass at the end removes any overlap. Hand-made
   places override it per tier; auto-arrange forgets them.
2. Keep the strict columns and only add dragging. Predictable, but it is not
   how a classic APM map looks, which is what was asked for.
3. Live physics that keeps moving. Alive, but tiers would drift on every
   refresh; layout.ts replaced exactly this. Places stored on the server per
   user, as a classic APM does, were also left out: a table and an API for a
   convenience, and Helios is kept small.

## Decided

- Storage: `localStorage`, one entry per map scope, `helios.map.places:<scope>`
  holding `{ name: [x, y] }` in layout units. The page gives the scope
  (`env|app` on the service map); a map with no scope can still be dragged but
  forgets on reload.
- Grid: 8 layout units. Free slot search: rings of grid steps around the drop
  point, nearest first, against every other tier's slot.
- Tween: about 450 ms, ease-out, on node positions; edges and labels are
  recomputed from the tweened positions each frame.

## Left to the builder

Exact radii, ring width, badge and shadow sizes (match the mockup), the shader
change for the shadow, and how the drag throttles repaints.
