import { useState } from 'react'

import { getCommit } from '../lib/api'
import type { CommitDetail, CommitFile } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useT } from '../i18n/I18nProvider'
import { ErrorState, Spinner } from '../ui/primitives'
import { patchLines } from './repo'

/*
 * One commit's diff, file by file.
 *
 * Files start folded past the first few: a commit that touches forty files is
 * usually one interesting change and thirty-nine renames, and unfolding all of
 * them pushes the interesting one off the screen.
 */

const OPEN_FIRST = 3

export function CommitDiff({ repositoryId, sha }: { repositoryId: number; sha: string }) {
  const t = useT()
  const detail = useResource<CommitDetail>((signal) => getCommit(repositoryId, sha, signal), [repositoryId, sha])

  if (detail.error) return <ErrorState error={detail.error} onRetry={detail.reload} />
  if (detail.loading || !detail.data) return <Spinner label={t('commits.diff.loading')} />

  const files = detail.data.file_changes ?? []
  return (
    <div className="commit-diff">
      {detail.data.message && <pre className="commit-message">{detail.data.message}</pre>}
      {files.length === 0 ? (
        <p className="commit-muted">{t('commits.diff.empty')}</p>
      ) : (
        files.map((file, i) => <FileDiff key={file.path + i} file={file} initiallyOpen={i < OPEN_FIRST} />)
      )}
      {detail.data.truncated && <p className="commit-muted">{t('commits.diff.truncated')}</p>}
    </div>
  )
}

function FileDiff({ file, initiallyOpen }: { file: CommitFile; initiallyOpen: boolean }) {
  const t = useT()
  const [open, setOpen] = useState(initiallyOpen)
  return (
    <div className="commit-file">
      <button type="button" className="commit-file-head" aria-expanded={open} onClick={() => setOpen((v) => !v)}>
        <span className={`commit-status commit-status-${file.status}`}>{statusLetter(file.status)}</span>
        <span className="commit-path">
          {file.old_path && file.old_path !== file.path ? `${file.old_path} → ${file.path}` : file.path}
        </span>
        <span className="commit-stat">
          <span className="commit-add">+{file.additions}</span> <span className="commit-del">−{file.deletions}</span>
        </span>
      </button>
      {open &&
        (file.patch ? (
          <pre className="commit-patch">
            {patchLines(file.patch).map((line, i) => (
              <span key={i} className={`commit-line commit-line-${line.kind}`}>
                {line.text}
                {'\n'}
              </span>
            ))}
          </pre>
        ) : (
          <p className="commit-muted">{t('commits.diff.binary')}</p>
        ))}
    </div>
  )
}

function statusLetter(status: string): string {
  switch (status) {
    case 'added':
    case 'A':
      return 'A'
    case 'removed':
    case 'deleted':
    case 'D':
      return 'D'
    case 'renamed':
    case 'R':
      return 'R'
    default:
      return 'M'
  }
}
