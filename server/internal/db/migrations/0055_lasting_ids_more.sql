-- foreign keys off
-- As 0053 (review #300) for the rest of what is named by its number and acted on, or kept by it
-- (review #303): an RSS source and its items, a download, an import, a move, an upload, a bookmark,
-- an artist and a name to divide, a passkey, a session, a user; a cover and a CUE or log file, which
-- a browser keeps by their numbers. A page left open on one deleted since must not delete, download,
-- merge or end the one that took its number, nor show the picture before.

CREATE TABLE rss_sources_new (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    name          TEXT NOT NULL,
    url           TEXT NOT NULL,
    interval_min  INTEGER NOT NULL DEFAULT 30,
    enabled       INTEGER NOT NULL DEFAULT 1,
    auto_download INTEGER NOT NULL DEFAULT 0,
    include_rules TEXT NOT NULL DEFAULT '',     -- one rule per line: every word must appear
    exclude_rules TEXT NOT NULL DEFAULT '',
    auth_user     TEXT NOT NULL DEFAULT '',     -- optional HTTP basic auth
    auth_pass     TEXT NOT NULL DEFAULT '',
    cookie        TEXT NOT NULL DEFAULT '',     -- optional Cookie header (private trackers)
    etag          TEXT NOT NULL DEFAULT '',
    last_modified TEXT NOT NULL DEFAULT '',
    -- 1: the next fetch only records what the feed holds now; auto-download then acts on what
    -- appears after it (set when a source is added and whenever auto-download is turned on).
    baseline      INTEGER NOT NULL DEFAULT 1,
    next_poll_at  INTEGER NOT NULL DEFAULT 0,
    last_poll_at  INTEGER NOT NULL DEFAULT 0,
    last_ok_at    INTEGER NOT NULL DEFAULT 0,
    failures      INTEGER NOT NULL DEFAULT 0,
    last_error    TEXT NOT NULL DEFAULT '',
    created_at    INTEGER NOT NULL,
    updated_at    INTEGER NOT NULL,
    auth_origins TEXT NOT NULL DEFAULT ''
) STRICT;
INSERT INTO rss_sources_new (id, name, url, interval_min, enabled, auto_download, include_rules, exclude_rules, auth_user, auth_pass, cookie, etag, last_modified, baseline, next_poll_at, last_poll_at, last_ok_at, failures, last_error, created_at, updated_at, auth_origins)
SELECT id, name, url, interval_min, enabled, auto_download, include_rules, exclude_rules, auth_user, auth_pass, cookie, etag, last_modified, baseline, next_poll_at, last_poll_at, last_ok_at, failures, last_error, created_at, updated_at, auth_origins FROM rss_sources;
DROP TABLE rss_sources;
ALTER TABLE rss_sources_new RENAME TO rss_sources;

CREATE TABLE rss_items_new (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    source_id     INTEGER NOT NULL REFERENCES rss_sources (id) ON DELETE CASCADE,
    guid          TEXT NOT NULL,
    title         TEXT NOT NULL,
    page          TEXT NOT NULL DEFAULT '',    -- the item's web page
    download      TEXT NOT NULL DEFAULT '',    -- a .torrent URL or magnet link; '' when there is only a page
    info_hash     TEXT NOT NULL DEFAULT '',    -- lowercase hex
    size          INTEGER NOT NULL DEFAULT 0,  -- bytes, 0 when unknown
    seeders       INTEGER NOT NULL DEFAULT -1, -- -1 when unknown
    published_at  INTEGER NOT NULL DEFAULT 0,
    first_seen_at INTEGER NOT NULL,
    baseline      INTEGER NOT NULL DEFAULT 0,  -- seen by a baseline fetch: never auto-downloaded
    download_id   INTEGER REFERENCES downloads (id) ON DELETE SET NULL,
    auto_state TEXT NOT NULL DEFAULT '',
    auto_tries INTEGER NOT NULL DEFAULT 0,
    auto_next INTEGER NOT NULL DEFAULT 0,
    auto_error TEXT NOT NULL DEFAULT '',
    UNIQUE (source_id, guid)
) STRICT;
INSERT INTO rss_items_new (id, source_id, guid, title, page, download, info_hash, size, seeders, published_at, first_seen_at, baseline, download_id, auto_state, auto_tries, auto_next, auto_error)
SELECT id, source_id, guid, title, page, download, info_hash, size, seeders, published_at, first_seen_at, baseline, download_id, auto_state, auto_tries, auto_next, auto_error FROM rss_items;
DROP TABLE rss_items;
ALTER TABLE rss_items_new RENAME TO rss_items;
CREATE INDEX rss_items_hash ON rss_items (info_hash);
CREATE INDEX rss_items_recent ON rss_items (source_id, first_seen_at DESC);

CREATE TABLE downloads_new (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    source          TEXT NOT NULL,             -- magnet URI, .torrent URL, or 'upload'
    name            TEXT NOT NULL DEFAULT '',
    info_hash       TEXT NOT NULL DEFAULT '',
    meta_gid        TEXT NOT NULL DEFAULT '',  -- aria2 download that fetches the metadata
    gid             TEXT NOT NULL DEFAULT '',  -- aria2 BitTorrent download
    state           TEXT NOT NULL,             -- metadata | selecting | downloading | paused | seeding | completed | failed | canceled
    dir             TEXT NOT NULL,
    files           TEXT NOT NULL DEFAULT '[]',-- JSON list: index, path, length, selected
    total_bytes     INTEGER NOT NULL DEFAULT 0,-- of the selected files
    done_bytes      INTEGER NOT NULL DEFAULT 0,
    uploaded_bytes  INTEGER NOT NULL DEFAULT 0,
    down_speed      INTEGER NOT NULL DEFAULT 0,
    up_speed        INTEGER NOT NULL DEFAULT 0,
    peers           INTEGER NOT NULL DEFAULT 0,
    error           TEXT NOT NULL DEFAULT '',
    import_batch_id INTEGER REFERENCES import_batches (id),
    files_removed   INTEGER NOT NULL DEFAULT 0,
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL,
    completed_at    INTEGER,
    auto_select INTEGER NOT NULL DEFAULT 0,
    paused_by TEXT NOT NULL DEFAULT '',
    round INTEGER NOT NULL DEFAULT 0,
    round_bytes INTEGER NOT NULL DEFAULT 0,
    done_before INTEGER NOT NULL DEFAULT 0,
    note TEXT NOT NULL DEFAULT '',
    round_work INTEGER NOT NULL DEFAULT 0,
    cleared_at INTEGER,
    uploaded_before INTEGER NOT NULL DEFAULT 0,
    grouping TEXT NOT NULL DEFAULT '',
    kind TEXT NOT NULL DEFAULT 'bt'
) STRICT;
INSERT INTO downloads_new (id, source, name, info_hash, meta_gid, gid, state, dir, files, total_bytes, done_bytes, uploaded_bytes, down_speed, up_speed, peers, error, import_batch_id, files_removed, created_at, updated_at, completed_at, auto_select, paused_by, round, round_bytes, done_before, note, round_work, cleared_at, uploaded_before, grouping, kind)
SELECT id, source, name, info_hash, meta_gid, gid, state, dir, files, total_bytes, done_bytes, uploaded_bytes, down_speed, up_speed, peers, error, import_batch_id, files_removed, created_at, updated_at, completed_at, auto_select, paused_by, round, round_bytes, done_before, note, round_work, cleared_at, uploaded_before, grouping, kind FROM downloads;
DROP TABLE downloads;
ALTER TABLE downloads_new RENAME TO downloads;
CREATE INDEX downloads_state ON downloads (state);

CREATE TABLE import_batches_new (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    kind        TEXT NOT NULL,             -- local | download | upload
    source      TEXT NOT NULL DEFAULT '',
    state       TEXT NOT NULL,             -- running | done
    created_at  INTEGER NOT NULL,
    finished_at INTEGER,
    preview INTEGER NOT NULL DEFAULT 0,
    options TEXT NOT NULL DEFAULT '{}',
    cleared_at INTEGER,
    root TEXT NOT NULL DEFAULT ''
) STRICT;
INSERT INTO import_batches_new (id, kind, source, state, created_at, finished_at, preview, options, cleared_at, root)
SELECT id, kind, source, state, created_at, finished_at, preview, options, cleared_at, root FROM import_batches;
DROP TABLE import_batches;
ALTER TABLE import_batches_new RENAME TO import_batches;

CREATE TABLE import_items_new (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    batch_id   INTEGER NOT NULL REFERENCES import_batches (id) ON DELETE CASCADE,
    local_path TEXT NOT NULL,
    rel_path   TEXT NOT NULL,
    state      TEXT NOT NULL,              -- pending | uploading | published | duplicate | skipped | failed
    error      TEXT NOT NULL DEFAULT '',
    info       TEXT,                       -- media.Info as JSON, including original tag bytes
    sha256     TEXT NOT NULL DEFAULT '',
    asset_id   INTEGER REFERENCES assets (id),
    entry_id   INTEGER REFERENCES album_entries (id),
    track_id   INTEGER REFERENCES tracks (id),
    updated_at INTEGER NOT NULL,
    role TEXT NOT NULL DEFAULT 'audio',
    plan TEXT,
    temp INTEGER NOT NULL DEFAULT 0,
    source_path TEXT NOT NULL DEFAULT '',
    source_kind TEXT NOT NULL DEFAULT '',
    source_sha256 TEXT NOT NULL DEFAULT '',
    source_size INTEGER NOT NULL DEFAULT 0,
    drive_id TEXT NOT NULL DEFAULT '',
    drive_parent TEXT NOT NULL DEFAULT '',
    drive_size INTEGER NOT NULL DEFAULT 0,
    source_piece INTEGER NOT NULL DEFAULT 0,
    source_cut TEXT NOT NULL DEFAULT '',
    ref TEXT NOT NULL DEFAULT '',
    fetch TEXT NOT NULL DEFAULT ''
) STRICT;
INSERT INTO import_items_new (id, batch_id, local_path, rel_path, state, error, info, sha256, asset_id, entry_id, track_id, updated_at, role, plan, temp, source_path, source_kind, source_sha256, source_size, drive_id, drive_parent, drive_size, source_piece, source_cut, ref, fetch)
SELECT id, batch_id, local_path, rel_path, state, error, info, sha256, asset_id, entry_id, track_id, updated_at, role, plan, temp, source_path, source_kind, source_sha256, source_size, drive_id, drive_parent, drive_size, source_piece, source_cut, ref, fetch FROM import_items;
DROP TABLE import_items;
ALTER TABLE import_items_new RENAME TO import_items;
CREATE INDEX import_items_asset ON import_items (asset_id);
CREATE INDEX import_items_batch ON import_items (batch_id, state);
CREATE INDEX import_items_entry ON import_items (entry_id);
CREATE INDEX import_items_track ON import_items (track_id);

CREATE TABLE moves_new (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    dest        TEXT NOT NULL,              -- 'drive' or a managed store's ID
    origin      TEXT NOT NULL DEFAULT '',   -- every file there: 'drive' or a store's ID; '' for albums
    albums      TEXT NOT NULL DEFAULT '',   -- JSON: the albums whose files move (their songs, cover, CUE and log, gallery)
    title       TEXT NOT NULL,              -- what moves: the location's name, or the first album's title
    state       TEXT NOT NULL,              -- running | waiting (tried again a while later) | done | canceled
    reason      TEXT NOT NULL DEFAULT '',   -- why it waits or stopped, for people: dest_offline, dest_full, origin_offline, staging...
    error       TEXT NOT NULL DEFAULT '',   -- and what was said
    next_at     INTEGER NOT NULL DEFAULT 0, -- when a waiting move is tried again
    created_at  INTEGER NOT NULL,
    finished_at INTEGER NOT NULL DEFAULT 0
) STRICT;
INSERT INTO moves_new (id, dest, origin, albums, title, state, reason, error, next_at, created_at, finished_at)
SELECT id, dest, origin, albums, title, state, reason, error, next_at, created_at, finished_at FROM moves;
DROP TABLE moves;
ALTER TABLE moves_new RENAME TO moves;

CREATE TABLE move_items_new (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    move_id    INTEGER NOT NULL REFERENCES moves (id) ON DELETE CASCADE,
    ref        TEXT NOT NULL,              -- the file where it was
    size       INTEGER NOT NULL,
    sha256     TEXT NOT NULL,
    mime       TEXT NOT NULL,
    kind       TEXT NOT NULL,              -- song | cover | sidecar | image
    name       TEXT NOT NULL,              -- the song's title, the file's name; the album's for a cover
    state      TEXT NOT NULL,              -- pending | done | skipped (no longer the library's there) | failed
    new_ref    TEXT NOT NULL DEFAULT '',
    reason     TEXT NOT NULL DEFAULT '',   -- why it failed: gone (no longer there), changed (other bytes there), error
    error      TEXT NOT NULL DEFAULT '',
    tries      INTEGER NOT NULL DEFAULT 0, -- failures that may pass (a network); the third fails it
    updated_at INTEGER NOT NULL,
    UNIQUE (move_id, ref)
) STRICT;
INSERT INTO move_items_new (id, move_id, ref, size, sha256, mime, kind, name, state, new_ref, reason, error, tries, updated_at)
SELECT id, move_id, ref, size, sha256, mime, kind, name, state, new_ref, reason, error, tries, updated_at FROM move_items;
DROP TABLE move_items;
ALTER TABLE move_items_new RENAME TO move_items;
CREATE INDEX move_items_move ON move_items (move_id, state);
CREATE INDEX move_items_ref ON move_items (ref);

CREATE TABLE uploads_new (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    grp        TEXT NOT NULL,              -- one client selection (album, folder, batch of files)
    path       TEXT NOT NULL,              -- relative path inside the selection
    size       INTEGER NOT NULL,
    sha256     TEXT NOT NULL DEFAULT '',   -- optional, checked on completion when given
    received   INTEGER NOT NULL DEFAULT 0,
    state      TEXT NOT NULL,              -- receiving | complete | imported
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    UNIQUE (grp, path)
) STRICT;
INSERT INTO uploads_new (id, grp, path, size, sha256, received, state, created_at, updated_at)
SELECT id, grp, path, size, sha256, received, state, created_at, updated_at FROM uploads;
DROP TABLE uploads;
ALTER TABLE uploads_new RENAME TO uploads;

CREATE TABLE bookmarks_new (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    track_id    INTEGER NOT NULL REFERENCES tracks (id) ON DELETE CASCADE,
    asset_id    INTEGER NOT NULL,           -- the file it was made on (kept after the file goes)
    duration_ms INTEGER NOT NULL DEFAULT 0, -- that file's length then
    position_ms INTEGER NOT NULL,
    name        TEXT NOT NULL,
    note        TEXT NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
) STRICT;
INSERT INTO bookmarks_new (id, track_id, asset_id, duration_ms, position_ms, name, note, created_at, updated_at)
SELECT id, track_id, asset_id, duration_ms, position_ms, name, note, created_at, updated_at FROM bookmarks;
DROP TABLE bookmarks;
ALTER TABLE bookmarks_new RENAME TO bookmarks;
CREATE INDEX bookmarks_track ON bookmarks (track_id, position_ms);

CREATE TABLE artists_new (
    id   INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL UNIQUE,
    kind TEXT NOT NULL DEFAULT ''
) STRICT;
INSERT INTO artists_new (id, name, kind)
SELECT id, name, kind FROM artists;
DROP TABLE artists;
ALTER TABLE artists_new RENAME TO artists;

CREATE TABLE artist_splits_new (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    name       TEXT NOT NULL UNIQUE,
    parts      TEXT,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
) STRICT;
INSERT INTO artist_splits_new (id, name, parts, created_at, updated_at)
SELECT id, name, parts, created_at, updated_at FROM artist_splits;
DROP TABLE artist_splits;
ALTER TABLE artist_splits_new RENAME TO artist_splits;

CREATE TABLE covers_new (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    sha256        TEXT NOT NULL UNIQUE,
    mime          TEXT NOT NULL,
    file_ref TEXT,
    created_at    INTEGER NOT NULL
) STRICT;
INSERT INTO covers_new (id, sha256, mime, file_ref, created_at)
SELECT id, sha256, mime, file_ref, created_at FROM covers;
DROP TABLE covers;
ALTER TABLE covers_new RENAME TO covers;

CREATE TABLE sidecars_new (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    album_id      INTEGER REFERENCES albums (id) ON DELETE SET NULL,
    name          TEXT NOT NULL,
    kind          TEXT NOT NULL,           -- cue | log
    sha256        TEXT NOT NULL,
    size          INTEGER NOT NULL,
    file_ref TEXT NOT NULL,
    created_at    INTEGER NOT NULL,
    UNIQUE (sha256, size, album_id)
) STRICT;
INSERT INTO sidecars_new (id, album_id, name, kind, sha256, size, file_ref, created_at)
SELECT id, album_id, name, kind, sha256, size, file_ref, created_at FROM sidecars;
DROP TABLE sidecars;
ALTER TABLE sidecars_new RENAME TO sidecars;
CREATE INDEX sidecars_album ON sidecars (album_id);

CREATE TABLE passkeys_new (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id       INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    credential_id BLOB NOT NULL UNIQUE,
    public_key    BLOB NOT NULL,
    sign_count    INTEGER NOT NULL DEFAULT 0,
    name          TEXT NOT NULL DEFAULT '',
    created_at    INTEGER NOT NULL,
    last_used_at  INTEGER NOT NULL DEFAULT 0
) STRICT;
INSERT INTO passkeys_new (id, user_id, credential_id, public_key, sign_count, name, created_at, last_used_at)
SELECT id, user_id, credential_id, public_key, sign_count, name, created_at, last_used_at FROM passkeys;
DROP TABLE passkeys;
ALTER TABLE passkeys_new RENAME TO passkeys;

CREATE TABLE sessions_new (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id      INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    token_hash   BLOB NOT NULL UNIQUE,
    name         TEXT NOT NULL DEFAULT '',
    created_at   INTEGER NOT NULL,
    last_used_at INTEGER NOT NULL
) STRICT;
INSERT INTO sessions_new (id, user_id, token_hash, name, created_at, last_used_at)
SELECT id, user_id, token_hash, name, created_at, last_used_at FROM sessions;
DROP TABLE sessions;
ALTER TABLE sessions_new RENAME TO sessions;

CREATE TABLE users_new (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    username      TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    created_at    INTEGER NOT NULL
) STRICT;
INSERT INTO users_new (id, username, password_hash, created_at)
SELECT id, username, password_hash, created_at FROM users;
DROP TABLE users;
ALTER TABLE users_new RENAME TO users;

-- The numbers the edit log names (an undo puts an artist, or a name to divide, back with its number).
UPDATE sqlite_sequence SET seq = max(seq, (SELECT coalesce(max(target_id), 0) FROM edits WHERE target = 'artist'))
WHERE name = 'artists';
INSERT INTO sqlite_sequence (name, seq) SELECT 'artists', max(target_id) FROM edits WHERE target = 'artist'
HAVING max(target_id) IS NOT NULL AND NOT EXISTS (SELECT 1 FROM sqlite_sequence WHERE name = 'artists');
UPDATE sqlite_sequence SET seq = max(seq, (SELECT coalesce(max(target_id), 0) FROM edits WHERE target = 'split'))
WHERE name = 'artist_splits';
INSERT INTO sqlite_sequence (name, seq) SELECT 'artist_splits', max(target_id) FROM edits WHERE target = 'split'
HAVING max(target_id) IS NOT NULL AND NOT EXISTS (SELECT 1 FROM sqlite_sequence WHERE name = 'artist_splits');
