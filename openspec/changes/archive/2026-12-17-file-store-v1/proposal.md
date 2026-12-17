## Why

The owner wants one private place for small files, reachable from any browser with
their Google login, that can also hand a single file to someone else by link.

## What Changes

- A Go web server with a folder-style tree of files: list, upload (multi-file,
  drag-and-drop), download, create folder, rename/move, delete.
- Metadata in Postgres (one database, migrations embedded and run at startup);
  bytes in one S3 bucket under random keys, so rename/move never copies bytes.
- Inline preview of images, PDFs, audio/video and text, served so uploaded HTML or
  SVG cannot run script on the app's origin.
- Share links: an unguessable `/s/<token>` URL per file, with optional expiry and
  revocation; the token is stored only as a hash.
- Access control: every route except `/s/...` and `/healthz` requires either a
  valid Cloudflare Access JWT for an allowed email (requests that came through
  Cloudflare) or a bearer token (loopback testing). `/s/...` is reachable by anyone
  holding a valid token. This adds the first database migration.
- Deployment files for the Mac mini: compose (app, s3mock, cloudflared) and an
  idempotent Cloudflare setup script (tunnel, DNS, Access app plus a bypass app
  for `/s/`).

Out of scope: multiple users or buckets, versioning, search, thumbnails in
listings, resumable or >100 MB uploads, folder share links, a public API contract.

## Capabilities

### New Capabilities

- `file-storage`: the folder tree and its operations (list, upload, download,
  mkdir, move/rename, delete), path rules and size limit.
- `file-preview`: which types preview inline and how user content is served safely.
- `share-links`: creating, using, expiring and revoking public links to one file.
- `access-control`: who may reach which route.

### Modified Capabilities

None.

## Impact

New code throughout; new dependencies (pgx, minio-go, go-oidc). New deployment
under `~/docker/files` on the mini, using the shared Postgres (`data` network) and
a new Cloudflare tunnel and Access applications.
