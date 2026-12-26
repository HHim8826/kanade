-- The lyrics as they are searched (each line normalized as titles are, one a line), written with
-- them, so that a search reads neither all of them again nor their times (review #319). A song
-- whose words changed any other way is without until the server starts again (EnsureLyricIndex).
CREATE TABLE lyric_index (
    track_id INTEGER PRIMARY KEY REFERENCES lyrics (track_id) ON DELETE CASCADE,
    text     TEXT NOT NULL
) STRICT;
CREATE TRIGGER lyric_index_stale AFTER UPDATE OF text ON lyrics BEGIN
    DELETE FROM lyric_index WHERE track_id = old.track_id;
END;
