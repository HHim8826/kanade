-- What a file owed to the trash was while the library kept it (review #322): its size and SHA-256
-- (0 and '' not known), and when it was last known to be there (ms). Another file put at its place
-- since is not the library's to move, now or when the move is tried again.
ALTER TABLE file_trash ADD COLUMN size INTEGER NOT NULL DEFAULT 0;
ALTER TABLE file_trash ADD COLUMN sha256 TEXT NOT NULL DEFAULT '';
ALTER TABLE file_trash ADD COLUMN kept_at INTEGER NOT NULL DEFAULT 0;
