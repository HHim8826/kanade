-- foreign keys off
-- A number given to a song, a file, an album, an album's entry, a playlist or a playlist's item is
-- never given to another (review #300): a page left open on a song deleted since, asking to delete
-- it, must not delete the song that took its number. SQLite gives a table's largest number again
-- once its row is gone unless the table is AUTOINCREMENT, which only making it anew can add; the
-- rows referring to these keep their numbers, the tables being remade with the foreign keys off
-- (dropping the old ones would otherwise take those rows with them) and checked before this is kept.
-- Numbers the edit log names (an undo puts a row back with its number) are not given either.

CREATE TABLE tracks_new (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    title        TEXT NOT NULL,
    artist       TEXT NOT NULL DEFAULT '',   -- display string as tagged
    version      TEXT NOT NULL DEFAULT '',   -- live / remix / re-recording, when known
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL,
    kind         TEXT NOT NULL DEFAULT 'music',
    mb_recording TEXT NOT NULL DEFAULT '',
    variant      TEXT NOT NULL DEFAULT '',
    composer     TEXT NOT NULL DEFAULT '',
    lyricist     TEXT NOT NULL DEFAULT '',
    arranger     TEXT NOT NULL DEFAULT '',
    vocals       TEXT NOT NULL DEFAULT '',
    title_key    TEXT NOT NULL DEFAULT ''
) STRICT;
INSERT INTO tracks_new (id, title, artist, version, created_at, updated_at, kind, mb_recording, variant, composer,
    lyricist, arranger, vocals, title_key)
SELECT id, title, artist, version, created_at, updated_at, kind, mb_recording, variant, composer,
    lyricist, arranger, vocals, title_key FROM tracks;
DROP TABLE tracks;
ALTER TABLE tracks_new RENAME TO tracks;

CREATE TABLE assets_new (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    sha256        TEXT NOT NULL,
    size          INTEGER NOT NULL,
    format        TEXT NOT NULL,
    codec         TEXT NOT NULL,
    sample_rate   INTEGER NOT NULL DEFAULT 0,
    bit_depth     INTEGER NOT NULL DEFAULT 0,
    channels      INTEGER NOT NULL DEFAULT 0,
    duration_ms   INTEGER NOT NULL DEFAULT 0,
    bitrate       INTEGER NOT NULL DEFAULT 0,
    audio_md5     TEXT NOT NULL DEFAULT '',
    file_ref      TEXT UNIQUE,
    state         TEXT NOT NULL,           -- uploading | verified | missing
    created_at    INTEGER NOT NULL,
    verified_at   INTEGER,
    UNIQUE (sha256, size)
) STRICT;
INSERT INTO assets_new (id, sha256, size, format, codec, sample_rate, bit_depth, channels, duration_ms, bitrate,
    audio_md5, file_ref, state, created_at, verified_at)
SELECT id, sha256, size, format, codec, sample_rate, bit_depth, channels, duration_ms, bitrate,
    audio_md5, file_ref, state, created_at, verified_at FROM assets;
DROP TABLE assets;
ALTER TABLE assets_new RENAME TO assets;

CREATE TABLE albums_new (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    title        TEXT NOT NULL,
    album_artist TEXT NOT NULL DEFAULT '',
    date         TEXT NOT NULL DEFAULT '',
    cover_id     INTEGER REFERENCES covers (id),
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL,
    catalog      TEXT NOT NULL DEFAULT '',
    edition      TEXT NOT NULL DEFAULT '',
    mb_release   TEXT NOT NULL DEFAULT '',
    merged_into  INTEGER REFERENCES albums (id) ON DELETE SET NULL,
    origin       TEXT
) STRICT;
INSERT INTO albums_new (id, title, album_artist, date, cover_id, created_at, updated_at, catalog, edition,
    mb_release, merged_into, origin)
SELECT id, title, album_artist, date, cover_id, created_at, updated_at, catalog, edition,
    mb_release, merged_into, origin FROM albums;
DROP TABLE albums;
ALTER TABLE albums_new RENAME TO albums;
CREATE INDEX albums_title ON albums (title, album_artist);
CREATE INDEX albums_origin ON albums (origin);

CREATE TABLE album_entries_new (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    album_id   INTEGER NOT NULL REFERENCES albums (id) ON DELETE CASCADE,
    track_id   INTEGER NOT NULL REFERENCES tracks (id),
    asset_id   INTEGER NOT NULL REFERENCES assets (id),
    disc_no    INTEGER NOT NULL DEFAULT 1,
    track_no   INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL,
    origin     TEXT,
    UNIQUE (album_id, disc_no, track_no, asset_id)
) STRICT;
INSERT INTO album_entries_new (id, album_id, track_id, asset_id, disc_no, track_no, created_at, origin)
SELECT id, album_id, track_id, asset_id, disc_no, track_no, created_at, origin FROM album_entries;
DROP TABLE album_entries;
ALTER TABLE album_entries_new RENAME TO album_entries;
CREATE INDEX album_entries_asset ON album_entries (asset_id);
CREATE INDEX album_entries_track ON album_entries (track_id, album_id);

CREATE TABLE playlists_new (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    name        TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL,
    rules       TEXT
) STRICT;
INSERT INTO playlists_new (id, name, description, created_at, updated_at, rules)
SELECT id, name, description, created_at, updated_at, rules FROM playlists;
DROP TABLE playlists;
ALTER TABLE playlists_new RENAME TO playlists;

CREATE TABLE playlist_items_new (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    playlist_id INTEGER NOT NULL REFERENCES playlists (id) ON DELETE CASCADE,
    pos         INTEGER NOT NULL,
    track_id    INTEGER NOT NULL REFERENCES tracks (id) ON DELETE CASCADE,
    album_id    INTEGER REFERENCES albums (id) ON DELETE SET NULL,
    asset_id    INTEGER REFERENCES assets (id) ON DELETE SET NULL,
    added_at    INTEGER NOT NULL
) STRICT;
INSERT INTO playlist_items_new (id, playlist_id, pos, track_id, album_id, asset_id, added_at)
SELECT id, playlist_id, pos, track_id, album_id, asset_id, added_at FROM playlist_items;
DROP TABLE playlist_items;
ALTER TABLE playlist_items_new RENAME TO playlist_items;
CREATE INDEX playlist_items_order ON playlist_items (playlist_id, pos);
CREATE INDEX playlist_items_track ON playlist_items (track_id);
CREATE INDEX playlist_items_asset ON playlist_items (asset_id);

-- The numbers the edit log names, past the rows still here.
UPDATE sqlite_sequence SET seq = max(seq, (SELECT coalesce(max(target_id), 0) FROM edits WHERE target = 'track'))
WHERE name = 'tracks';
INSERT INTO sqlite_sequence (name, seq) SELECT 'tracks', max(target_id) FROM edits WHERE target = 'track'
HAVING max(target_id) IS NOT NULL AND NOT EXISTS (SELECT 1 FROM sqlite_sequence WHERE name = 'tracks');
UPDATE sqlite_sequence SET seq = max(seq, (SELECT coalesce(max(target_id), 0) FROM edits WHERE target = 'album'))
WHERE name = 'albums';
INSERT INTO sqlite_sequence (name, seq) SELECT 'albums', max(target_id) FROM edits WHERE target = 'album'
HAVING max(target_id) IS NOT NULL AND NOT EXISTS (SELECT 1 FROM sqlite_sequence WHERE name = 'albums');
UPDATE sqlite_sequence SET seq = max(seq, (SELECT coalesce(max(target_id), 0) FROM edits WHERE target = 'entry'))
WHERE name = 'album_entries';
INSERT INTO sqlite_sequence (name, seq) SELECT 'album_entries', max(target_id) FROM edits WHERE target = 'entry'
HAVING max(target_id) IS NOT NULL AND NOT EXISTS (SELECT 1 FROM sqlite_sequence WHERE name = 'album_entries');
