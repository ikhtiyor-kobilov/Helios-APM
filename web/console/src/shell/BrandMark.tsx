import './brand.css'

/*
 * Sirius: the brightest star in the night sky, and the small companion that
 * circles it. The favicons in public/ draw the same two shapes at twice the
 * size, and the alert one turns the companion red.
 *
 * It is decoration, so it stays out of the accessibility tree: the link around
 * it already says where it goes.
 */
export function BrandMark() {
  return (
    <span className="brand-mark" aria-hidden="true">
      <svg viewBox="0 0 16 16">
        <path d="M7 .2C7.7 4.6 9.4 6.9 13.4 8 9.4 9.1 7.7 11.4 7 15.8 6.3 11.4 4.6 9.1.6 8 4.6 6.9 6.3 4.6 7 .2Z" />
        <circle cx="13" cy="3" r="1.7" />
      </svg>
    </span>
  )
}
