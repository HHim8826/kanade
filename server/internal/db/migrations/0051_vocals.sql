-- Whether songs have a singing voice (vocal detection): each file's score from the voice model, and
-- what the user said of a song, which goes before it.
CREATE TABLE vocals (
    asset_id    INTEGER PRIMARY KEY REFERENCES assets (id) ON DELETE CASCADE,
    voice       REAL,                      -- the mean probability of a voice; NULL: not told (error says why)
    share       REAL,                      -- the share of the song's patches more likely with a voice
    speech      REAL,                      -- the mean probability of talk (the Discogs styles of speech)
    talk        REAL,                      -- the share of its patches sounding like talk: a drama among the music
    model       TEXT NOT NULL,             -- the model that told: another's results are made again
    error       TEXT NOT NULL DEFAULT '',
    analyzed_at INTEGER NOT NULL
) STRICT;

-- '' (as the model and the title say) | yes (sung) | no (instrumental) | talk: set by the user.
ALTER TABLE tracks ADD COLUMN vocals TEXT NOT NULL DEFAULT '';
