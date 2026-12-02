-- +goose Up
-- 00021_actor_input_writes counts, on Postgres, the writes to actors and
-- lease_resources that a task document is built from (see 00020_input_writes).
-- A SQLite unit of work holds the database's one write lock from its start, so
-- SQLite needs no count: this version changes nothing here and keeps both
-- dialects at one schema version.
SELECT 1;

-- +goose Down
SELECT 1;
