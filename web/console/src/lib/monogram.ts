/** One or two letters for a person's avatar, wherever one is drawn: the first
 *  two words of what the account is called. An account named after its address
 *  goes by the part before the @, so the domain is nobody's surname. `?` when
 *  it is called nothing, which is what an instance with authentication off
 *  looks like. */
export function monogram(name: string): string {
  const words = name.split('@')[0]!.split(/[\s._-]+/).filter(Boolean)
  if (words.length === 0) return '?'
  if (words.length === 1) return words[0]!.slice(0, 2).toUpperCase()
  return (words[0]![0]! + words[1]![0]!).toUpperCase()
}
