-- Where a feed's site is searched, with {keyword} where the words go, for one whose own address does
-- not tell (an uncommon parameter, the words in the path, another address). Empty: found by itself.
ALTER TABLE rss_sources ADD COLUMN search_url TEXT NOT NULL DEFAULT '';
