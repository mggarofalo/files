# access-control Specification

## Purpose

Make sure only the owner reaches the store, while share links and the health check stay reachable without a login.

## Requirements

### Requirement: Cloudflare path
A request that came through Cloudflare (it carries `Cf-Ray`) to any route other than `/s/...` and `/healthz` SHALL be allowed only with a `Cf-Access-Jwt-Assertion` whose signature verifies against the team's certificates and whose issuer, audience, expiry and email (one of the allowed emails, case-insensitive) are valid. The bearer token SHALL NOT be accepted on this path.

#### Scenario: Valid owner
- **WHEN** a request through Cloudflare carries a valid JWT for an allowed email
- **THEN** it is served

#### Scenario: Wrong email, audience or expired
- **WHEN** the JWT is for another email, another Access app, or has expired
- **THEN** the server responds 403

#### Scenario: Missing JWT
- **WHEN** a request through Cloudflare carries no JWT, even with a correct bearer token
- **THEN** the server responds 403

### Requirement: Loopback path
A request without `Cf-Ray` SHALL be allowed only with `Authorization: Bearer <local token>`, compared in constant time. If no local token is configured, such requests SHALL be refused.

#### Scenario: Wrong token
- **WHEN** a direct request carries no or a wrong bearer token
- **THEN** the server responds 401

### Requirement: Public routes
`/s/<token>` and `/healthz` SHALL need no authentication.

#### Scenario: Health
- **WHEN** anyone requests `/healthz`
- **THEN** the server answers 200 when the database is reachable, else 503, with no other detail

### Requirement: Cross-origin writes
State-changing requests SHALL be refused with 403 when the browser reports they came from another origin.

#### Scenario: Cross-site form post
- **WHEN** a page on another site posts to `/api/delete` with the owner's cookies
- **THEN** the server responds 403 and nothing is deleted
