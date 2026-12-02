-- +goose Up
-- A task document is also built from actor rows (a lease holder's way back, the
-- stranded lease holder's way back, a holder's kind behind the tag marks) and
-- from the resources of its leases (SPEC 5.3), and tasks.Store.InputsOf reads
-- both. Their writes are counted as 00020_input_writes counts the others, so a
-- keyed task write that reads its document while one is made, or made and
-- undone, discards that read. Every write of an actor moves its last_seen_at,
-- which no document shows, so an actor's write is counted only when another of
-- its columns changes: otherwise every request would count as a write to every
-- document's inputs.
CREATE TRIGGER count_input_write AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON lease_resources
	FOR EACH STATEMENT EXECUTE FUNCTION count_input_write();
CREATE TRIGGER count_input_write AFTER UPDATE ON actors
	FOR EACH ROW WHEN ((to_jsonb(OLD) - 'last_seen_at') IS DISTINCT FROM (to_jsonb(NEW) - 'last_seen_at'))
	EXECUTE FUNCTION count_input_write();

-- +goose Down
DROP TRIGGER count_input_write ON actors;
DROP TRIGGER count_input_write ON lease_resources;
