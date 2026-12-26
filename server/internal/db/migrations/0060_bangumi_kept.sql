-- What Bangumi last said of a linked person's collections, as JSON: its API can take half a minute
-- to answer, so what it said is shown at once while it is asked again. Keys: s/<subject> how they
-- collected it (null: not), t/<subject> the tags people put on it, p/<type>/<offset> a page of their
-- collections, tags the person's own with how many collections have each. It goes with the link.
CREATE TABLE bangumi_kept (
    user_id INTEGER NOT NULL REFERENCES bangumi_links (user_id) ON DELETE CASCADE,
    key     TEXT NOT NULL,
    data    TEXT NOT NULL,
    read_at INTEGER NOT NULL, -- ms: when it was asked
    PRIMARY KEY (user_id, key)
) STRICT, WITHOUT ROWID;
