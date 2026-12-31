-- Feeds are read better now (sizes, hashes, times that only some sites give, each its own way): what
-- was no size is unknown, and every feed is fetched whole once more, which fills in the items it has.
UPDATE rss_items SET size = 0 WHERE size < 1024;
UPDATE rss_sources SET etag = '', last_modified = '', next_poll_at = 0;
