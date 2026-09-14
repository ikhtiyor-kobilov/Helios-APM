import { useT } from '../i18n/I18nProvider'

/*
 * The way past the navigation.
 *
 * The shell puts a thirteen-link rail and eight top-bar controls in front of
 * every page. Somebody on a keyboard or a screen reader walks all of it before
 * reaching what they came for, once per route — which is the whole reason this
 * link is the first thing in the document and is offered on every page rather
 * than only on the long ones.
 *
 * It is invisible until it has the focus. That is not a trick to hide it: a
 * skip link nobody needs is clutter in a dense console, and one that appears
 * the moment the focus arrives is exactly as visible as it needs to be.
 */
export function SkipLink() {
  const t = useT()

  return (
    <a
      className="skip-link"
      href="#content"
      onClick={(event) => {
        const main = document.getElementById('content')
        if (!main) return
        // The focus is moved here rather than left to the fragment jump. A
        // fragment scrolls the viewport, but Safari and Firefox have both
        // shipped versions that leave the focus where it was — so the next Tab
        // goes back into the navigation the operator just skipped.
        event.preventDefault()
        main.focus()
        // Guarded: jsdom has no layout and therefore no scrollIntoView.
        main.scrollIntoView?.()
      }}
    >
      {t('shell.skip')}
    </a>
  )
}
