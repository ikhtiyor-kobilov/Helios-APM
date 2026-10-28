import { tokenize, type Lang } from '../lib/syntax'
import { CopyButton } from './CopyButton'
import './CodeBlock.css'

/*
 * Code, statements, scripts and logs, set apart from prose: monospaced on the
 * void background, lightly coloured by language, with a copy button in the
 * corner because the next thing done with them is pasting them elsewhere.
 */

/** The text, coloured; for a `<code>` that already has its own layout (a
 *  clipped table cell). */
export function Highlighted({ text, lang }: { text: string; lang?: Lang }) {
  return (
    <>
      {tokenize(text, lang).map((token, i) =>
        token.kind ? (
          <span key={i} className={`syn-${token.kind}`}>
            {token.text}
          </span>
        ) : (
          token.text
        ),
      )}
    </>
  )
}

export function CodeBlock({ text, lang, className }: { text: string; lang?: Lang; className?: string }) {
  return (
    <div className={['code-block', className].filter(Boolean).join(' ')}>
      <pre>
        <code>
          <Highlighted text={text} lang={lang} />
        </code>
      </pre>
      <CopyButton text={text} className="code-block-copy" />
    </div>
  )
}
