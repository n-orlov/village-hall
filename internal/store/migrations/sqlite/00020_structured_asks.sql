-- +goose Up
-- Structured asks (SPEC 4.5): asks.options turns from a JSON list of strings
-- into a JSON list of choices {"label","description","recommended"}, and an ask
-- gets multi, picks (a JSON list of labels) and note. Each string option becomes
-- a choice with that label, an empty description and no recommendation. The
-- label is carried over as its JSON text (`->`), so a padded, multi-line or
-- NUL-holding label stays exactly as stored; of exactly equal labels in one ask
-- the first stays, and the order is kept. Labels are compared decoded (`value`),
-- so two JSON spellings of one label are equal. An answered ask gets no picks and
-- its answer as its note.
ALTER TABLE asks ADD COLUMN multi INTEGER NOT NULL DEFAULT 0 CHECK (multi IN (0, 1));
ALTER TABLE asks ADD COLUMN picks TEXT NOT NULL DEFAULT '[]';
ALTER TABLE asks ADD COLUMN note TEXT;
UPDATE asks SET note = answer WHERE state = 'answered';
UPDATE asks SET options = (
    SELECT '[' || COALESCE(group_concat('{"label":' || label || ',"description":"","recommended":false}', ',' ORDER BY first), '') || ']'
    FROM (SELECT asks.options -> key AS label, MIN(key) AS first
          FROM json_each(asks.options)
          GROUP BY value));

-- +goose Down
-- The labels go back as a string list; descriptions, recommendations, multi,
-- picks and note are dropped.
UPDATE asks SET options = (
    SELECT '[' || COALESCE(group_concat(asks.options -> ('$[' || key || '].label'), ',' ORDER BY key), '') || ']'
    FROM json_each(asks.options));
ALTER TABLE asks DROP COLUMN note;
ALTER TABLE asks DROP COLUMN picks;
ALTER TABLE asks DROP COLUMN multi;
