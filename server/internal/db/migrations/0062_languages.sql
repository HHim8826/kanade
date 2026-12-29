-- What an edit was, as a code and its parameters (JSON), for the clients to say in the user's
-- language (D17). Edits from before have none and are shown by their summary as it was written, which
-- is still written for the versions before this one.
ALTER TABLE edit_groups ADD COLUMN code TEXT NOT NULL DEFAULT '';
ALTER TABLE edit_groups ADD COLUMN params TEXT;

-- The language a sign-in elsewhere began in, for the page it ends on.
ALTER TABLE oauth_states ADD COLUMN locale TEXT NOT NULL DEFAULT '';
