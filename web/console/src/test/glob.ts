import { readdirSync } from 'node:fs'

/** Every file under `root` with the given extension, as a path relative to
 *  `root`, sorted so a failing test names the same file on every machine. */
export function glob(root: string, extension: string): string[] {
  const found: string[] = []
  const walk = (prefix: string) => {
    for (const entry of readdirSync(`${root}${prefix}`, { withFileTypes: true })) {
      if (entry.name === 'node_modules') continue
      if (entry.isDirectory()) walk(`${prefix}${entry.name}/`)
      else if (entry.name.endsWith(extension)) found.push(`${prefix}${entry.name}`)
    }
  }
  walk('')
  return found.sort()
}
