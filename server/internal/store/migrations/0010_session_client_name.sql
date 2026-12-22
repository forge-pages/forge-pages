-- What a session's client calls itself, for people to recognise it; `client` stays the kind of session.
ALTER TABLE sessions ADD COLUMN client_name TEXT NOT NULL DEFAULT '';
