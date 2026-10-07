import { apiDelete, apiGet, apiPost } from './client'

/* --- code intelligence ----------------------------------------------------- */

export type RepositoryProvider = 'github' | 'gitlab' | 'gitlab_self_managed' | 'local'
export type IndexStatus = 'pending' | 'indexing' | 'ready' | 'failed'

/** A connected repository. There is no token field anywhere in this type: the
 *  API stores a *reference* to a secret and resolves it server-side, so a
 *  credential never reaches the browser even for an admin. */
export interface Repository {
  id: number
  name: string
  provider: RepositoryProvider
  url: string
  project_identifier: string
  default_branch: string
  local_path: string
  services: string[] | null
  auth_secret_ref?: string
  /** Whether a provider token is stored. The token itself never comes back. */
  has_token?: boolean
  indexing_status: IndexStatus
  indexed_commit?: string
  indexed_at?: string
  last_error?: string
}

export type CodeSeverity = 'low' | 'medium' | 'high' | 'critical'

export interface CodeFinding {
  id: string
  rule_id: string
  rule: string
  severity: CodeSeverity
  file: string
  line: number
  function?: string
  evidence: string
  explanation: string
  recommendation: string
}

export interface CodeHotspot {
  file: string
  line: number
  function?: string
  symbol?: string
  errors: number
  executions: number
  latency_ns: number
  last_change?: string
  hotspot_score: number
  runtime_error_score: number
  latency_score: number
  frequency_score: number
  change_score: number
  grade: string
  explanation: string
}

/** `high` is only reachable where the runtime is already paying for a static
 *  risk. A finding on its own never gets there, which is the whole point of
 *  the intersection. */
export type CodeConfidence = 'low' | 'medium' | 'high'

export interface CodeDiagnosis {
  file: string
  line: number
  function?: string
  confidence: CodeConfidence
  score: number
  static?: CodeFinding[] | null
  runtime?: CodeHotspot | null
  changed_in_deployment: boolean
  evidence: string[] | null
  summary: string
}

export interface CodeMeasurement {
  label: string
  value: number
  unit?: string
}

/** The measured case for or against one location. `proven` false is a real
 *  answer, not a failure: it means the numbers do not support the claim. */
export interface CodeProof {
  file: string
  line: number
  function?: string
  measurements: CodeMeasurement[] | null
  failure_rate: number
  conclusion: string
  proven: boolean
}

export interface CodeAnalysis {
  repository: Repository
  service: string
  from: string
  to: string
  hotspots: CodeHotspot[] | null
  diagnoses: CodeDiagnosis[] | null
  proofs?: CodeProof[] | null
}

export interface CodeSymbol {
  file: string
  name: string
  kind: string
  package?: string
  receiver?: string
  start_line: number
  end_line: number
}

export interface CodeRoute {
  method: string
  path: string
  handler: string
  file: string
  line: number
}

export interface CodeLocation {
  file: string
  line: number
  function?: string
  symbol?: string
  commit?: string
  confidence: number
  method: string
  explanation: string
}

export interface CodePathStep {
  symbol: string
  file: string
  line: number
  score: number
  grade: string
  position: number
}

export interface CodeLocateResult {
  repository: Repository
  locations: CodeLocation[] | null
  findings?: CodeFinding[] | null
  code_path?: CodePathStep[] | null
}

export interface BlameLine {
  line: number
  sha: string
  short?: string
  author: string
  email?: string
  when: string
  summary?: string
  text?: string
}

export interface CodeCommit {
  sha: string
  short: string
  author: string
  email?: string
  when: string
  subject: string
  files?: { path: string; added: number; deleted: number; status?: string }[] | null
}

export function getRepositories(signal?: AbortSignal): Promise<{ repositories: Repository[] | null }> {
  return apiGet('/repositories', signal ? { signal } : {})
}

export function createRepository(
  repo: Partial<Repository> & { access_token?: string },
): Promise<Repository> {
  return apiPost<Repository>('/repositories', repo)
}

export function deleteRepository(id: number): Promise<void> {
  return apiDelete<void>(`/repositories/${id}`)
}

/** The finished run, when the server indexed it here and now. */
export interface IndexRunSummary {
  commit: string
  mode: string
  files_indexed: number
  files_skipped: number
  symbols: number
  findings: number
}

/** The accepted run, when the server put it on its indexing queue. A full run
 *  of a large repository is minutes, which is longer than any proxy in front
 *  of the API will hold a connection open, so the repository's own status is
 *  what says when it finished. */
export interface IndexRunQueued {
  status: 'queued' | 'already_queued'
  repository_id: number
}

export type IndexRunResult = IndexRunSummary | IndexRunQueued

export function isQueuedRun(result: IndexRunResult): result is IndexRunQueued {
  return 'status' in result
}

/** Asks for an indexing run. An instance with a queue answers immediately and
 *  indexes in the background; one without still runs it inline and answers
 *  with the summary, so both shapes have to be handled. */
export function indexRepository(
  id: number,
  mode: 'full' | 'incremental' = 'incremental',
): Promise<IndexRunResult> {
  return apiPost(`/repositories/${id}/index`, {}, { params: { mode, async: 'true' } })
}

/** The code beneath an incident, measured over the window the investigation
 *  itself was computed over. A 404 means one of two different things — nothing
 *  has analysed the incident, or no repository is connected for its service —
 *  and the panel says which. */
export function getIncidentCode(id: number, signal?: AbortSignal): Promise<CodeAnalysis> {
  return apiGet<CodeAnalysis>(`/incidents/${id}/code`, signal ? { signal } : {})
}

/** The line range is `from`/`to` because that is what the endpoint calls it —
 *  line numbers, not a time window, which is the one place in this client
 *  where those two names mean something else. */
/** Maps a runtime signal — a span's code attributes, a stack trace, an
 *  endpoint — to ranked source locations. A POST because a stack trace does
 *  not fit in a query string, not because anything changes. */
export function locateCode(
  request: {
    service: string
    code_file?: string
    code_line?: number
    code_function?: string
    stack?: string
    http_method?: string
    http_route?: string
    operation?: string
  },
  signal?: AbortSignal,
): Promise<CodeLocateResult> {
  return apiPost<CodeLocateResult>('/code/locate', request, signal ? { signal } : {})
}

/* --- commits ---------------------------------------------------------------- */

export interface RepoCommit {
  sha: string
  short_sha: string
  title: string
  message?: string
  author: string
  email?: string
  avatar_url?: string
  timestamp: string
  web_url?: string
  additions: number
  deletions: number
  files?: number
  parents?: number
  repository_id?: number
  repository?: string
  services?: string[] | null
}

export interface CommitFile {
  path: string
  old_path?: string
  status: string
  additions: number
  deletions: number
  patch?: string
}

export interface CommitDetail extends RepoCommit {
  file_changes: CommitFile[] | null
  truncated?: boolean
}

export interface CommitsResponse {
  commits: RepoCommit[] | null
  repositories: number
  /** Repository name → why it could not be read. */
  errors?: Record<string, string> | null
}

export function getCommits(
  query: { from?: string; to?: string; range?: string; service?: string; limit?: number },
  signal?: AbortSignal,
): Promise<CommitsResponse> {
  return apiGet<CommitsResponse>('/commits', { params: { ...query }, ...(signal ? { signal } : {}) })
}

export function getCommit(repositoryId: number, sha: string, signal?: AbortSignal): Promise<CommitDetail> {
  return apiGet<CommitDetail>(
    `/repositories/${repositoryId}/commits/${encodeURIComponent(sha)}`,
    signal ? { signal } : {},
  )
}
