import { useT } from '../i18n/I18nProvider'
import { useWatchlist } from './WatchlistProvider'
import './watchlist.css'

/*
 * The star beside a service's name. A toggle, so it says whether it is on
 * with aria-pressed rather than by swapping its label: a screen reader then
 * announces "Watch orders, toggle button, pressed".
 */
export function StarButton({ name }: { name: string }) {
  const t = useT()
  const { isWatched, toggle } = useWatchlist()
  const on = isWatched(name)
  return (
    <button
      type="button"
      className={on ? 'star-button is-on' : 'star-button'}
      aria-pressed={on}
      aria-label={t('watch.star', { name })}
      title={on ? t('watch.unstar.hint') : t('watch.star.hint')}
      onClick={(event) => {
        // A star inside a clickable row or card is its own click.
        event.preventDefault()
        event.stopPropagation()
        toggle(name)
      }}
    >
      <svg viewBox="0 0 16 16" aria-hidden="true">
        <path d="M8 1.8l1.9 3.9 4.3.6-3.1 3 .7 4.3L8 11.6l-3.8 2 .7-4.3-3.1-3 4.3-.6z" />
      </svg>
    </button>
  )
}
