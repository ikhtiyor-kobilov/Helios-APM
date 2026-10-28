/*
 * Just enough colour to read a statement or a script at a glance: keywords,
 * strings, numbers, comments, variables, log levels, Markdown headings. Not a
 * parser — a token that fools one of these patterns is drawn in the wrong
 * colour, never dropped, because every character of the input comes back out
 * in order and the copy button copies the original text anyway.
 */

export type Lang = 'sql' | 'shell' | 'log' | 'markdown'

export type TokenKind = 'keyword' | 'string' | 'number' | 'comment' | 'variable' | 'error' | 'warn' | 'heading' | 'code'

export type Token = { text: string; kind?: TokenKind }

const SQL_KEYWORDS =
  'select|from|where|and|or|not|in|is|null|as|join|left|right|inner|outer|full|cross|on|using|group|by|order|having|limit|offset|insert|into|values|update|set|delete|create|table|alter|drop|index|distinct|union|all|case|when|then|else|end|with|returning|asc|desc|between|like|ilike|exists|count|sum|avg|min|max|begin|commit|rollback|primary|key|foreign|references|default|true|false|for|conflict|do|nothing|explain|analyze'

const STRING = String.raw`'(?:[^'\\]|\\.)*'|"(?:[^"\\]|\\.)*"`
const NUMBER = String.raw`\b\d+(?:\.\d+)?\b`

/* Each rule is one alternative of a single regex, earlier rules winning, so a
   `--` inside a string stays a string. No capturing groups inside a rule. */
const RULES: Record<Lang, { flags: string; rules: [TokenKind, string][] }> = {
  sql: {
    flags: 'gi',
    rules: [
      ['comment', String.raw`--[^\n]*|/\*[\s\S]*?\*/`],
      ['string', STRING],
      ['variable', String.raw`\$\d+|\?|(?<![:\w]):\w+`],
      ['keyword', String.raw`\b(?:${SQL_KEYWORDS})\b`],
      ['number', NUMBER],
    ],
  },
  shell: {
    flags: 'gm',
    rules: [
      ['comment', String.raw`(?:^|(?<=\s))#[^\n]*`],
      ['string', STRING],
      ['variable', String.raw`\$\{[^}\n]*\}|\$\w+`],
      ['keyword', String.raw`(?<=^|\s)--?[A-Za-z][\w-]*`],
    ],
  },
  log: {
    flags: 'g',
    rules: [
      ['error', String.raw`\b(?:ERROR|FATAL|PANIC|CRITICAL|SEVERE|Exception|Error)\b`],
      ['warn', String.raw`\b(?:WARN|WARNING)\b`],
      ['comment', String.raw`\b\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:[.,]\d+)?(?:Z|[+-]\d{2}:?\d{2})?`],
      ['variable', String.raw`[\w./-]+\.\w+:\d+`],
      ['string', STRING],
      ['number', NUMBER],
    ],
  },
  markdown: {
    flags: 'gm',
    rules: [
      ['heading', String.raw`^#{1,6} [^\n]*`],
      ['code', String.raw`^\`\`\`[^\n]*|\`[^\`\n]+\``],
      ['keyword', String.raw`\*\*[^*\n]+\*\*|^[ \t]*(?:[-*+]|\d+\.)(?= )`],
    ],
  },
}

/* shortcut: past this size the text is shown plain, so a megabyte postmortem
   does not become a hundred thousand spans; raise it if that ever reads badly. */
const MAX_HIGHLIGHT = 100_000

export function tokenize(text: string, lang?: Lang): Token[] {
  if (!lang || text.length > MAX_HIGHLIGHT) return [{ text }]
  const { flags, rules } = RULES[lang]
  const pattern = new RegExp(rules.map(([, source]) => `(${source})`).join('|'), flags)
  const tokens: Token[] = []
  let at = 0
  for (const match of text.matchAll(pattern)) {
    if (match[0] === '') continue
    if (match.index > at) tokens.push({ text: text.slice(at, match.index) })
    const rule = match.findIndex((group, i) => i > 0 && group !== undefined) - 1
    tokens.push({ text: match[0], kind: rules[rule][0] })
    at = match.index + match[0].length
  }
  if (at < text.length) tokens.push({ text: text.slice(at) })
  return tokens
}
