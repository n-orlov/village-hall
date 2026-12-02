-- +goose Up
-- input_writes (SPEC 5.3) is the Postgres count of the writes to the tables a
-- task document is built from, which a keyed task write reads to tell that no
-- other transaction wrote them while its READ COMMITTED unit read the document.
-- A SQLite unit of work holds the database's one write lock from its start, so
-- nothing else writes while it reads, and SQLite needs no count: this version
-- changes nothing here and keeps both dialects at one schema version.
SELECT 1;

-- +goose Down
SELECT 1;
