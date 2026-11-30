-- +goose Up
-- An index of the notes by creation time (SPEC 4.8, 4.10), so the lower bound of
-- a no-cursor read (`now` and both catch-up modes) is decided without a scan of
-- the notes table: the check that no note created at or after the bound has an
-- id below the newest note created before it is a range of this index, which
-- holds only the notes of the window, and not a walk of every note below the
-- bound. Indexes only: no row changes. The DDL is the same in both dialects.
CREATE INDEX notes_created_at ON notes (created_at, id);

-- +goose Down
DROP INDEX notes_created_at;
