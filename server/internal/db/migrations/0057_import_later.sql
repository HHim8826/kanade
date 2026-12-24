-- A file to convert, or a disc image to cut, that waits for room: its batch's own songs, made before
-- it, fill the staging budget until they are imported. The batch imports those first, then goes back
-- to make the rest (one that could not used to wait ten minutes for each file, then fail it).
ALTER TABLE import_items ADD COLUMN later INTEGER NOT NULL DEFAULT 0;
