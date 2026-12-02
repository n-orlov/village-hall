-- +goose Up
-- input_writes (SPEC 5.3): a count of the statements that wrote any table a task
-- document is built from (tasks, task_deps, asks, leases, task_tags,
-- initiative_tags: the tables tasks.Store.InputsOf reads). A sequence is not
-- transactional, so a write is counted the moment it is made, whatever
-- transaction made it and whether or not it has committed yet; the transaction
-- that made it also counts it in its own setting vh.input_writes, so a reader
-- can tell its own writes from another transaction's. A keyed task write reads
-- its document inside a READ COMMITTED unit of work, where each statement sees
-- the latest commit; it answers a read only when no other transaction wrote
-- these tables between the count before the read and the count after it, so a
-- change made and undone while the document was read (a dependency added, then
-- removed) is never in one statement of the document and not in another.
CREATE SEQUENCE input_writes;

-- +goose StatementBegin
CREATE FUNCTION count_input_write() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	PERFORM nextval('input_writes');
	PERFORM set_config('vh.input_writes',
		(COALESCE(NULLIF(current_setting('vh.input_writes', true), ''), '0')::bigint + 1)::text, true);
	RETURN NULL;
END
$$;
-- +goose StatementEnd

CREATE TRIGGER count_input_write AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON tasks
	FOR EACH STATEMENT EXECUTE FUNCTION count_input_write();
CREATE TRIGGER count_input_write AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON task_deps
	FOR EACH STATEMENT EXECUTE FUNCTION count_input_write();
CREATE TRIGGER count_input_write AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON asks
	FOR EACH STATEMENT EXECUTE FUNCTION count_input_write();
CREATE TRIGGER count_input_write AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON leases
	FOR EACH STATEMENT EXECUTE FUNCTION count_input_write();
CREATE TRIGGER count_input_write AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON task_tags
	FOR EACH STATEMENT EXECUTE FUNCTION count_input_write();
CREATE TRIGGER count_input_write AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON initiative_tags
	FOR EACH STATEMENT EXECUTE FUNCTION count_input_write();

-- +goose Down
DROP TRIGGER count_input_write ON initiative_tags;
DROP TRIGGER count_input_write ON task_tags;
DROP TRIGGER count_input_write ON leases;
DROP TRIGGER count_input_write ON asks;
DROP TRIGGER count_input_write ON task_deps;
DROP TRIGGER count_input_write ON tasks;
DROP FUNCTION count_input_write();
DROP SEQUENCE input_writes;
