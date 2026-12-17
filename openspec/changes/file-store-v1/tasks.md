## 1. Core

- [x] 1.1 Path rules in `internal/tree` (normalise, validate, parent, join, subtree test); unit tests cover the `Paths` scenarios
- [x] 1.2 Postgres metadata in `internal/meta`: embedded migrations run at startup, entries and share-link queries; integration tests against a real Postgres (skipped without `FILES_TEST_DATABASE_URL`)
- [x] 1.3 Object storage in `internal/blob`: interface, minio-go implementation, in-memory fake; minio test against s3mock (skipped without `FILES_TEST_S3_ENDPOINT`)
- [x] 1.4 Operations in `internal/store` (upload with replace, mkdir, move, delete, share create/resolve/revoke); tests cover the file-storage and share-links scenarios

## 2. HTTP

- [x] 2.1 Auth middleware in `internal/auth` (Cloudflare JWT path, loopback bearer path, public routes); tests with a local JWKS cover every access-control scenario
- [x] 2.2 Handlers, templates and drag-and-drop JS in `internal/web`, with safe byte serving and preview; handler tests cover upload limit (413), conflicts (409), preview headers and share-link 404s
- [x] 2.3 `cmd/files` wiring, config from the environment, graceful shutdown, `/healthz`; `go test ./...` passes

## 3. Delivery

- [x] 3.1 Dockerfile (static, non-root, read-only friendly) and CI job building it and publishing `ghcr.io/mggarofalo/files` from `main`; CI runs the integration tests with Postgres and s3mock services
- [x] 3.2 `deploy/` compose, up script and idempotent Cloudflare setup (tunnel, DNS, Access app, `/s/` bypass app); documented in AGENTS.md
- [ ] 3.3 End-to-end check on the mini: upload, list, download, preview, move, delete, share link (curl on loopback); login redirect and a share link through Cloudflare

## Workflow follow-up

- Archive with `openspec archive file-store-v1 -y` as the last commit on `feat/file-store-v1`.
