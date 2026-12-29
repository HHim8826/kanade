-- For batches of many thousands of files: a source's files by their references (canceling a batch
-- and settling it looked through every file ever imported for each of its own); and, asked for each
-- song, the files that wait for a later part, the album a group's files went to, and whether a folder
-- has songs still to come.
CREATE INDEX import_items_ref ON import_items (ref);
CREATE INDEX import_items_later ON import_items (batch_id, state) WHERE later = 1;
CREATE INDEX import_items_group ON import_items (batch_id, CASE WHEN json_valid(plan) THEN json_extract(plan, '$.group') END)
    WHERE entry_id IS NOT NULL;
CREATE INDEX import_items_folder ON import_items (batch_id, rel_path) WHERE state = 'pending';
