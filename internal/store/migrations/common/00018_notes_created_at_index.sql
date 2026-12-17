-- +goose Up
-- An index of the notes by creation time (SPEC 4.8, 4.10), so the lower bound of
-- a no-cursor read (`now` and both catch-up modes) is decided without a scan of
-- the notes table: the first id and the number of the notes created at or after
-- the bound (`SELECT MIN(id), COUNT(*) ... WHERE created_at >= ?`, notes.WindowSQL)
-- are a range of this index, which holds only the notes of the window, and not a
-- walk of every note below the bound; the count of the notes from that id up is a
-- range of the primary key. Indexes only: no row changes. The DDL is the same in
-- both dialects.
CREATE INDEX notes_created_at ON notes (created_at, id);

-- +goose Down
DROP INDEX notes_created_at;
