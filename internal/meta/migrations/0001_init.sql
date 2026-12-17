-- Files and folders, keyed by canonical path (see internal/tree). The root "/"
-- is implicit and has no row. Byte-wise collation so prefix tests are exact.
CREATE TABLE entries (
    id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    path         text        COLLATE "C" NOT NULL UNIQUE,
    parent       text        COLLATE "C" NOT NULL,
    name         text        COLLATE "C" NOT NULL,
    is_dir       boolean     NOT NULL,
    object_key   text        UNIQUE,
    size         bigint      NOT NULL DEFAULT 0 CHECK (size >= 0),
    content_type text        NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    CHECK (is_dir = (object_key IS NULL)),
    CHECK (path <> '/')
);
CREATE INDEX entries_listing ON entries (parent, is_dir DESC, name);

-- Public links to one file. Only the SHA-256 of the token is kept.
CREATE TABLE shares (
    id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    entry_id     uuid        NOT NULL REFERENCES entries (id) ON DELETE CASCADE,
    token_hash   bytea       NOT NULL UNIQUE,
    created_at   timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz,
    revoked_at   timestamptz,
    downloads    integer     NOT NULL DEFAULT 0,
    last_used_at timestamptz
);
CREATE INDEX shares_entry ON shares (entry_id);
