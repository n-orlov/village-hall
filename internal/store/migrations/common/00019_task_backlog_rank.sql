-- +goose Up
-- tasks.backlog_rank (SPEC 4.3): where a task stands in the hand-ordered backlog of
-- its initiative; a lower rank is nearer the top. Additive: every task that exists
-- before this migration is backfilled to seq * 1024, so the existing order is
-- creation order with room between neighbours for a move. The DEFAULT 0 only lets
-- the ALTER run on a table that has rows; the create path always writes the rank.
-- seq is cast to BIGINT before the multiply: on PostgreSQL seq is an INTEGER and
-- INTEGER * INTEGER overflows from seq 2097152 on, while the rank fits a BIGINT for
-- every seq. The DDL is the same in both dialects.
ALTER TABLE tasks ADD COLUMN backlog_rank BIGINT NOT NULL DEFAULT 0;
UPDATE tasks SET backlog_rank = CAST(seq AS BIGINT) * 1024;
CREATE INDEX tasks_initiative_backlog_rank ON tasks (initiative_id, backlog_rank);

-- +goose Down
DROP INDEX tasks_initiative_backlog_rank;
ALTER TABLE tasks DROP COLUMN backlog_rank;
