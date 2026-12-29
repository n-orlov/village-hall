-- +goose Up
-- Structured asks (SPEC 4.5): asks.options turns from a JSON list of strings
-- into a JSON list of choices {"label","description","recommended"}, and an ask
-- gets multi, picks (a JSON list of labels) and note. Each string option becomes
-- a choice with that label, an empty description and no recommendation. The
-- label is carried over as its JSON text (the json type, not jsonb, which
-- refuses \u0000), so a padded, multi-line or NUL-holding label stays exactly as
-- stored; of exactly equal labels in one ask the first stays, and the order is
-- kept. Labels are compared decoded, so two JSON spellings of one label are
-- equal. Postgres text holds no NUL, so the compared copy (never the stored one)
-- is rewritten first, one to one: each escaped backslash as \u005c (which leaves
-- every remaining \u0000 a real NUL), then U+0001 doubled, then NUL as U+0001
-- U+0002. An answered ask gets no picks and its answer as its note.
ALTER TABLE asks ADD COLUMN multi BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE asks ADD COLUMN picks TEXT NOT NULL DEFAULT '[]';
ALTER TABLE asks ADD COLUMN note TEXT;
UPDATE asks SET note = answer WHERE state = 'answered';
UPDATE asks SET options = (
    SELECT '[' || COALESCE(string_agg('{"label":' || label || ',"description":"","recommended":false}', ',' ORDER BY first), '') || ']'
    FROM (SELECT (array_agg(e::text ORDER BY n))[1] AS label, MIN(n) AS first
          FROM json_array_elements(asks.options::json) WITH ORDINALITY AS o(e, n)
          GROUP BY regexp_replace(regexp_replace(regexp_replace(e::text,
                       '\\\\', '\\u005c', 'g'),
                       '\\u0001', '\\u0001\\u0001', 'g'),
                       '\\u0000', '\\u0001\\u0002', 'g')::json #>> '{}') AS labels);

-- +goose Down
-- The labels go back as a string list; descriptions, recommendations, multi,
-- picks and note are dropped. Every choice stored at this version starts with
-- its label (the migration above and domain.Choice write it first), and the
-- label's JSON text is cut out of it: `->` would refuse \u0000.
UPDATE asks SET options = (
    SELECT '[' || COALESCE(string_agg(substring(e::text from '^\{"label":("(\\.|[^"\\])*")'), ',' ORDER BY n), '') || ']'
    FROM json_array_elements(asks.options::json) WITH ORDINALITY AS o(e, n));
ALTER TABLE asks DROP COLUMN note;
ALTER TABLE asks DROP COLUMN picks;
ALTER TABLE asks DROP COLUMN multi;
