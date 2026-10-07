import type { RepositoryProvider } from '../lib/api'

/*
 * What a pasted URL already says.
 *
 * A person connecting a repository has its URL in their clipboard and nothing
 * else in mind. The provider and the project are both in that URL, so the
 * form asks for them only when they cannot be read out of it — a GitLab on a
 * company's own host looks like any other host.
 */

export interface ParsedRepoURL {
  url: string
  provider: RepositoryProvider
  project: string
  /** True when the provider was read from the host rather than guessed. */
  certain: boolean
}

export function parseRepoURL(raw: string): ParsedRepoURL | null {
  let text = raw.trim()
  if (!text) return null
  // git@host:group/project.git → https://host/group/project
  const ssh = /^git@([^:]+):(.+)$/.exec(text)
  if (ssh) text = `https://${ssh[1]}/${ssh[2]}`
  if (!/^https?:\/\//i.test(text)) text = `https://${text}`

  let parsed: URL
  try {
    parsed = new URL(text)
  } catch {
    return null
  }
  const project = parsed.pathname
    .replace(/\.git$/, '')
    .replace(/\/-\/.*$/, '')
    .replace(/\/(tree|blob|commits?)\/.*$/, '')
    .replace(/^\/+|\/+$/g, '')
  if (!project.includes('/')) return null

  const host = parsed.hostname.toLowerCase()
  const url = `${parsed.protocol}//${parsed.host}/${project}`
  if (host === 'github.com' || host === 'www.github.com') {
    return { url, provider: 'github', project, certain: true }
  }
  if (host === 'gitlab.com') return { url, provider: 'gitlab', project, certain: true }
  if (host.includes('github')) return { url, provider: 'github', project, certain: false }
  // Anything else is most often a GitLab somebody runs themselves.
  return { url, provider: 'gitlab_self_managed', project, certain: false }
}

/** Splits a unified diff into lines the viewer can colour. */
export function patchLines(patch: string): { kind: 'add' | 'del' | 'hunk' | 'ctx'; text: string }[] {
  return patch.split('\n').map((text) => {
    if (text.startsWith('@@')) return { kind: 'hunk', text }
    if (text.startsWith('+')) return { kind: 'add', text }
    if (text.startsWith('-')) return { kind: 'del', text }
    return { kind: 'ctx', text }
  })
}
