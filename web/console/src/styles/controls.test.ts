import { readFileSync } from 'node:fs'

import { describe, expect, it } from 'vitest'

import { glob } from '../test/glob'

/*
 * A stylesheet test, because this bug class cannot be caught any other way.
 *
 * styles/global.css styles select, input and textarea by element on purpose —
 * the comment above those rules explains why a class could not. But an element
 * selector is the weakest one there is, and a route stylesheet that writes
 * `.log-field select { background: var(--bg-raised) }` silently outranks it.
 * The `background` shorthand then resets background-image, which is where the
 * caret lives, and the `padding` shorthand resets the padding-right that keeps
 * the selected label off it. The control loses its arrow, or keeps the arrow
 * and prints the label underneath it — both of which shipped.
 *
 * jsdom has no layout, so neither failure is visible to a rendering test. What
 * is visible is the declaration that causes it, so that is what this asserts.
 */

/* From the package root rather than from `import.meta.url`: under the jsdom
   environment that URL is the document's, not a file:// one. */
const ROOT = `${process.cwd()}/src/`

/** The stylesheets that are allowed to say what a control looks like. */
const OWNERS = ['styles/global.css', 'ui/Select.css']

/** Properties that break the caret or the room reserved for it. A route
 *  stylesheet may still size a control — min-width, width, height, grid — it
 *  may not repaint it. */
const APPEARANCE = ['appearance', '-webkit-appearance', 'background', 'background-image', 'padding']

interface Rule {
  selector: string
  declarations: string[]
}

/** Every innermost rule in a stylesheet. The body pattern excludes braces, so
 *  an at-rule's own opener is skipped over rather than read as a selector. */
export function rules(css: string): Rule[] {
  const withoutComments = css.replace(/\/\*[\s\S]*?\*\//g, '')
  const found: Rule[] = []
  for (const match of withoutComments.matchAll(/([^{}]*)\{([^{}]*)\}/g)) {
    const selector = match[1].trim()
    if (!selector || selector.startsWith('@')) continue
    found.push({
      selector,
      declarations: match[2]
        .split(';')
        .map((declaration) => declaration.split(':')[0].trim().toLowerCase())
        .filter(Boolean),
    })
  }
  return found
}

/** Whether a selector list targets the `select` element itself, as opposed to
 *  the `.select` class or a word that merely contains it. */
export function targetsSelectElement(selector: string): boolean {
  return selector
    .split(',')
    .some((one) => /(^|[\s>+~])select(?![\w-])/.test(one.trim()))
}

describe('rules', () => {
  it('reads a flat rule', () => {
    expect(rules('a { color: red; background: blue }')).toEqual([
      { selector: 'a', declarations: ['color', 'background'] },
    ])
  })

  it('reads inside an at-rule without reading the at-rule as a selector', () => {
    expect(rules('@media (width < 900px) { a { color: red } }')).toEqual([
      { selector: 'a', declarations: ['color'] },
    ])
  })

  it('ignores comments', () => {
    expect(rules('/* select { padding: 0 } */ a { color: red }')).toEqual([
      { selector: 'a', declarations: ['color'] },
    ])
  })
})

describe('targetsSelectElement', () => {
  it('finds the element', () => {
    expect(targetsSelectElement('select')).toBe(true)
    expect(targetsSelectElement('.log-field select')).toBe(true)
    expect(targetsSelectElement('.admin-form input, .admin-form select')).toBe(true)
    expect(targetsSelectElement('.x > select')).toBe(true)
  })

  it('leaves the class and its lookalikes alone', () => {
    expect(targetsSelectElement('.select')).toBe(false)
    expect(targetsSelectElement('.log-row-selected')).toBe(false)
    expect(targetsSelectElement('::selection')).toBe(false)
    expect(targetsSelectElement('.sel-option[aria-selected="true"]')).toBe(false)
  })
})

describe('the console stylesheets', () => {
  const sheets = glob(ROOT, '.css').filter((path) => !OWNERS.includes(path))

  it('has stylesheets to check', () => {
    expect(sheets.length).toBeGreaterThan(5)
  })

  it.each(sheets)('%s does not repaint a <select>', (path) => {
    const offenders = rules(readFileSync(`${ROOT}${path}`, 'utf8'))
      .filter((rule) => targetsSelectElement(rule.selector))
      .flatMap((rule) =>
        rule.declarations
          .filter((declaration) => APPEARANCE.includes(declaration))
          .map((declaration) => `${rule.selector} { ${declaration} }`),
      )
    expect(offenders).toEqual([])
  })

})

/*
 * And the reason the rules above are now only a backstop.
 *
 * Styling a `<select>` by element fixed the box and never the popup, because
 * the popup is drawn by the desktop: a white sheet in the platform's UI font,
 * over a dark console, with no room for a second line. That was true of all
 * thirty-three of them, across fifteen routes, and it stayed true however
 * carefully the element was styled.
 *
 * So the console draws its own — ui/Select.tsx, and ui/Field.tsx for the ones
 * with a visible name beside them. This asserts the native element does not
 * come back. It is a source test rather than a rendering one for the usual
 * reason: nothing about a native dropdown fails in jsdom, and nothing about it
 * looks wrong until somebody opens it on Linux.
 */
describe('the console markup', () => {
  const sources = glob(ROOT, '.tsx').filter((path) => !path.endsWith('.test.tsx'))

  it('has components to check', () => {
    expect(sources.length).toBeGreaterThan(20)
  })

  it.each(sources)('%s opens no dropdown the desktop draws', (path) => {
    /* The opening tag only. The word appears in prose in three files that
       explain why it is gone, and a test that cannot say so in a comment is a
       test nobody can edit. */
    const source = readFileSync(`${ROOT}${path}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '')
    expect(source).not.toMatch(/<select[\s>]/)
    expect(source).not.toMatch(/<option[\s>]/)
  })
})
