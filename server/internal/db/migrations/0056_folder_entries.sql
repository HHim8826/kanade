-- Songs put on an album made of their folder (FolderGroups) were not named by the import of their file:
-- a CUE sheet or pictures imported later from the folder found no album, and making the download a
-- collection added the songs again instead of moving them. The same for songs taken off an album
-- when that was undone. Such an entry has an origin (one added to an album by hand has none) and no
-- import record that names it.
UPDATE import_items SET entry_id = (SELECT min(e.id) FROM album_entries e
	WHERE e.track_id = import_items.track_id AND e.asset_id = import_items.asset_id AND e.origin IS NOT NULL
	AND NOT EXISTS (SELECT 1 FROM import_items x WHERE x.entry_id = e.id))
WHERE entry_id IS NULL AND role = 'audio' AND state = 'published' AND (SELECT count(*) FROM album_entries e
	WHERE e.track_id = import_items.track_id AND e.asset_id = import_items.asset_id AND e.origin IS NOT NULL
	AND NOT EXISTS (SELECT 1 FROM import_items x WHERE x.entry_id = e.id)) = 1;

-- 0053 numbered songs past those here and in the edit log, but a deleted song keeps its listening,
-- which the next song given its number would take.
UPDATE sqlite_sequence SET seq = max(seq, (SELECT coalesce(max(track_id), 0) FROM listening)) WHERE name = 'tracks';
INSERT INTO sqlite_sequence (name, seq) SELECT 'tracks', max(track_id) FROM listening
HAVING max(track_id) IS NOT NULL AND NOT EXISTS (SELECT 1 FROM sqlite_sequence WHERE name = 'tracks');
