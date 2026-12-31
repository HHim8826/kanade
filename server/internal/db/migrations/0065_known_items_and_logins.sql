-- A length below 1 MB was that of the .torrent file, not of what it holds, and what the feed says of a
-- known item now replaces what was read wrong of it before (times, links): every feed is fetched whole
-- once more for that.
UPDATE rss_items SET size = 0 WHERE size < 1048576;
UPDATE rss_sources SET etag = '', last_modified = '', next_poll_at = 0;
-- A login that had ended 90 days after it was made stays ended, now that use renews one: its row was
-- only removed when it was tried again.
DELETE FROM sessions WHERE created_at < (unixepoch() - 7776000) * 1000 AND last_used_at < created_at + 7776000000;
