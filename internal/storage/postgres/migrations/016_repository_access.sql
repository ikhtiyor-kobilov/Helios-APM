-- A repository can now be connected by its URL alone.
--
-- Until now every repository needed a working tree on the API's own disk,
-- because the only thing that read it was the indexer. The change timeline
-- reads commits from the provider's API instead, and that needs no clone:
-- an empty local_path means "linked, not indexed", and indexing such a
-- repository says so rather than running git in whatever directory the
-- process happens to be in.
ALTER TABLE code_repositories ALTER COLUMN local_path SET DEFAULT '';

-- The provider token, for a private repository. It is stored rather than
-- referenced by an environment variable name because connecting a repository
-- from the console should not need a redeploy, which is the same trade the
-- notification channels' bot tokens already make. It is write-only: no read
-- path returns it, and the API reports only whether one is set.
ALTER TABLE code_repositories ADD COLUMN IF NOT EXISTS access_token TEXT NOT NULL DEFAULT '';
