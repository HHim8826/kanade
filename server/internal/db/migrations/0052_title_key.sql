-- What a song's title is matched by against an instrumental of it on the same album (vocal
-- detection: a song the model is not sure of is sung when its album has its instrumental): the
-- title's letters and digits, lowercase; of an instrumental, without the note that says so. Set with
-- the variant; EnsureVariants fills it in for the songs from before.
ALTER TABLE tracks ADD COLUMN title_key TEXT NOT NULL DEFAULT '';
