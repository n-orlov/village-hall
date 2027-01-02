-- +goose Up
-- Access data (SPEC 4.13): the grants of people, what a key may do, the address
-- of a broadcast note and of a notice lease, and the access a stored answer was
-- made with. Every `operator` row, a person, gets the grant `admin` with scope
-- `all`, and every key becomes `agent`, `delegate`, follow-me with no handle
-- prefix. Notes and notices stay unaddressed (a null `audience`) and a stored
-- answer names no access. No event is written and no other row is touched. A
-- migrated grant's id is its person's id: the grants are made at one instant, so
-- "the earliest admin", by time and then id, is the person whose row is oldest.
--
-- A grant, a key and an address with a scope other than `all` or `follow` list
-- their members in the join table: initiative ids for `initiatives`, tags for
-- `tags`.
CREATE TABLE grants (
    n          INTEGER PRIMARY KEY AUTOINCREMENT,
    id         TEXT    NOT NULL UNIQUE,
    actor_id   TEXT    NOT NULL REFERENCES actors (id),
    role       TEXT    NOT NULL CHECK (role IN ('viewer', 'agent', 'operator', 'admin')),
    scope      TEXT    NOT NULL CHECK (scope IN ('all', 'initiatives', 'tags')),
    created_at BIGINT  NOT NULL,
    created_by TEXT    NOT NULL,
    CHECK (role <> 'admin' OR scope = 'all')
);
CREATE INDEX grants_actor_id ON grants (actor_id);
CREATE TABLE grant_members (
    grant_id TEXT NOT NULL REFERENCES grants (id) ON DELETE CASCADE,
    member   TEXT NOT NULL,
    PRIMARY KEY (grant_id, member)
);
INSERT INTO grants (id, actor_id, role, scope, created_at, created_by)
    SELECT id, id, 'admin', 'all', CAST((julianday('now') - 2440587.5) * 86400000 AS INTEGER), 'system:migration'
    FROM actors WHERE kind = 'operator' ORDER BY first_seen_at, id;

ALTER TABLE api_keys ADD COLUMN role TEXT NOT NULL DEFAULT 'agent' CHECK (role IN ('viewer', 'agent', 'operator', 'admin'));
ALTER TABLE api_keys ADD COLUMN scope TEXT NOT NULL DEFAULT 'follow' CHECK (scope IN ('follow', 'initiatives', 'tags'));
ALTER TABLE api_keys ADD COLUMN delegate INTEGER NOT NULL DEFAULT 0 CHECK (delegate IN (0, 1));
ALTER TABLE api_keys ADD COLUMN handle_prefix TEXT NOT NULL DEFAULT '';
UPDATE api_keys SET delegate = 1;
CREATE TABLE api_key_members (
    key_id TEXT NOT NULL REFERENCES api_keys (id),
    member TEXT NOT NULL,
    PRIMARY KEY (key_id, member)
);

ALTER TABLE notes ADD COLUMN audience TEXT CHECK (audience IN ('all', 'initiatives', 'tags'));
CREATE TABLE note_audience (
    note_id TEXT NOT NULL REFERENCES notes (id),
    member  TEXT NOT NULL,
    PRIMARY KEY (note_id, member)
);
ALTER TABLE leases ADD COLUMN audience TEXT CHECK (audience IN ('all', 'initiatives', 'tags'));
CREATE TABLE lease_audience (
    lease_id TEXT NOT NULL REFERENCES leases (id),
    member   TEXT NOT NULL,
    PRIMARY KEY (lease_id, member)
);

ALTER TABLE idempotency_keys ADD COLUMN access TEXT;

-- The one row says the first start gave its grants (SPEC 3.2). The migration
-- writes none, so the first `serve` on this schema finds none.
CREATE TABLE first_start (
    id      INTEGER PRIMARY KEY CHECK (id = 1),
    done_at BIGINT  NOT NULL
);

-- +goose Down
DROP TABLE first_start;
ALTER TABLE idempotency_keys DROP COLUMN access;
DROP TABLE lease_audience;
ALTER TABLE leases DROP COLUMN audience;
DROP TABLE note_audience;
ALTER TABLE notes DROP COLUMN audience;
DROP TABLE api_key_members;
ALTER TABLE api_keys DROP COLUMN handle_prefix;
ALTER TABLE api_keys DROP COLUMN delegate;
ALTER TABLE api_keys DROP COLUMN scope;
ALTER TABLE api_keys DROP COLUMN role;
DROP TABLE grant_members;
DROP INDEX grants_actor_id;
DROP TABLE grants;
