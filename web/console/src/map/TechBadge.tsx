import type { Technology } from './technology'
import { identify } from './technology'
import type { TopologyNode } from '../lib/api'

/*
 * The same five silhouettes the canvas draws, as SVG, for the panels beside it.
 *
 * Drawn twice rather than shared because the two renderers have nothing in
 * common — one is a 2D context taking imperative calls, the other is markup —
 * and the thing that has to agree between them is the *shape*, which is short
 * enough to state twice and is covered by a test that walks every entry in the
 * catalogue. Sharing it would mean an abstraction over "draw an ellipse" that
 * neither side would be clearer for.
 *
 * No logos. A console that shipped two dozen trademarked marks would be
 * shipping somebody else's licence terms along with them, and a generated shape
 * scales to whatever size a row needs without a sprite sheet.
 */

interface Props {
  tech: Technology
  size?: number
  /** Announced to a reader who cannot see it. Off by default: in a row that
   *  already says "PostgreSQL" beside it, the icon is decoration and naming it
   *  twice is noise. */
  labelled?: boolean
}

export function TechBadge({ tech, size = 18, labelled = false }: Props) {
  const stroke = tech.accent
  const fill = 'none'

  return (
    <svg
      className="tech-badge"
      width={size}
      height={size}
      viewBox="0 0 24 24"
      role={labelled ? 'img' : 'presentation'}
      aria-label={labelled ? tech.label : undefined}
      aria-hidden={labelled ? undefined : true}
      style={{ color: stroke }}
    >
      <Shape tech={tech} fill={fill} />
    </svg>
  )
}

function Shape({ tech, fill }: { tech: Technology; fill: string }) {
  const common = {
    fill,
    stroke: 'currentColor',
    strokeWidth: 1.6,
    strokeLinejoin: 'round' as const,
    strokeLinecap: 'round' as const,
  }

  switch (tech.shape) {
    case 'database':
      return (
        <g {...common}>
          <ellipse cx="12" cy="6" rx="7.5" ry="3" />
          <path d="M4.5 6v12c0 1.7 3.4 3 7.5 3s7.5-1.3 7.5-3V6" />
          <path d="M4.5 12c0 1.7 3.4 3 7.5 3s7.5-1.3 7.5-3" />
        </g>
      )
    case 'cache':
      return (
        <g {...common}>
          <ellipse cx="12" cy="12" rx="9" ry="7" />
          <path d="M9 15.5 12.5 10h3" />
        </g>
      )
    case 'queue':
      return (
        <g {...common}>
          <rect x="3" y="6" width="4" height="12" rx="1.2" />
          <rect x="10" y="6" width="4" height="12" rx="1.2" />
          <rect x="17" y="6" width="4" height="12" rx="1.2" />
        </g>
      )
    case 'external':
      return (
        <g {...common}>
          <circle cx="12" cy="12" r="8.5" />
          <ellipse cx="12" cy="12" rx="3.6" ry="8.5" />
          <path d="M3.5 12h17" />
        </g>
      )
    default:
      return (
        <g {...common}>
          <rect x="3.5" y="3.5" width="17" height="17" rx="4.5" />
        </g>
      )
  }
}

/**
 * The icon and the product's name, for a header.
 *
 * The name is the product's own and is not translated: PostgreSQL is
 * PostgreSQL in every locale, and a catalogue entry for it would be a
 * translation nobody should make.
 */
export function TechChip({
  node,
  size = 16,
}: {
  node: Pick<TopologyNode, 'kind' | 'facet' | 'connection_type'>
  size?: number
}) {
  const tech = identify(node)
  return (
    <span className="tech-chip" style={{ borderColor: `${tech.accent}55` }}>
      <TechBadge tech={tech} size={size} />
      <span className="tech-chip-mono">{tech.label}</span>
    </span>
  )
}
