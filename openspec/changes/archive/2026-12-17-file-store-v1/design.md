## Context

Single owner, a few thousand files at most, each ≤ 100 MB (Cloudflare's free-plan
request body limit). Runs on the Mac mini next to other compose projects; the
shared Postgres is on the external `data` network; s3mock supplies S3.

## Goals / Non-Goals

Goals: simple, safe by default, cheap rename/move, nothing secret in the repo.
Non-goals: multi-user, scale, a JSON API for third parties.

## Decisions

- **Layers.** `internal/tree` (path rules, pure), `internal/meta` (Postgres,
  migrations), `internal/blob` (S3 interface + minio-go implementation),
  `internal/store` (the operations, combining meta and blob), `internal/auth`
  (middleware), `internal/web` (handlers, templates, static JS), `cmd/files`
  (wiring). Handlers depend on `store`, which depends on small interfaces.
- **One `entries` table** for files and folders keyed by full path (`/a/b.txt`) with
  a `parent` column for listing. Moving a folder rewrites the paths of its subtree
  in one transaction. Folders are explicit rows so empty folders exist; uploads
  create missing ancestors.
- **Bytes under a random key** (UUID). Upload writes the object first, then the
  row; delete removes rows first, then objects. A failure can leave an orphan
  object (harmless) but never a row without bytes.
- **Overwrite is explicit**: uploading onto an existing file returns 409 unless the
  request asks to replace it.
- **Auth** mirrors msgarchive: a request carrying `Cf-Ray` came through Cloudflare
  and must carry a valid `Cf-Access-Jwt-Assertion` (signature from the team's certs,
  issuer, AUD, expiry, allowed email); the bearer token is never accepted on that
  path. Other requests (the loopback port) need the bearer token. Mutations are
  also protected by Go's `http.CrossOriginProtection`.
- **Share links**: 32 random bytes, base64url, stored as SHA-256. Cloudflare gets a
  second Access app on `<host>/s/` with a Bypass policy; the app checks the token.
- **Safe serving**: every byte response has `X-Content-Type-Options: nosniff` and a
  `Content-Security-Policy: sandbox` (PDF excepted, because browsers refuse to run
  their PDF viewer in a sandbox; PDFs execute no script on the origin). Only an
  allow-list of types is ever served inline; everything else is an attachment.
  Text preview is rendered server-side into an escaped `<pre>`.

## Risks / Trade-offs

- Orphan objects after a crash mid-delete → acceptable; could add a sweep later.
- The loopback port trusts anyone on the mini with the token file → same as msgarchive.
- Migrations are forward-only; the previous image can run against a schema only
  if later migrations are additive. This is the first migration, so no existing rows.
