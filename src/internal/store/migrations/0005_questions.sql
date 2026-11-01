-- Questions game: a conversation / prompt-deck catalogue plus its community
-- feedback. The catalogue (question) is seeded from data/questions.json via
-- totem-seed and loaded into an in-memory deck by totemd at startup; the running
-- game reads that deck (a Game has no DB handle). Votes and suggestions are
-- runtime state and live here. Moderation is out of band via totem-admin.
--
-- NOTE: the migration runner splits this file on ';' and strips '--' comments,
-- so no statement may contain a ';' inside a string literal (datetime('now') is
-- fine). Keep that in mind when editing.

CREATE TABLE question (
    id         INTEGER PRIMARY KEY,
    slug       TEXT UNIQUE NOT NULL,                      -- stable key, like the totem slug
    category   TEXT NOT NULL CHECK (category IN ('icebreaker','getting-to-know-you','deep','relationship','know-yourself','playful')),
    depth      TEXT NOT NULL CHECK (depth IN ('light','medium','deep')),
    text_en    TEXT NOT NULL DEFAULT '',                  -- English (seeded first)
    text_it    TEXT NOT NULL DEFAULT '',                  -- Italian (DeepL pass, may be empty)
    text_nl    TEXT NOT NULL DEFAULT '',                  -- Dutch (DeepL pass, may be empty)
    status     TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active','hidden')),
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    updated_at TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE INDEX idx_question_category ON question(status, category, depth);

CREATE TABLE question_vote (                              -- one like/dislike per voter per question
    question_id INTEGER NOT NULL REFERENCES question(id) ON DELETE CASCADE,
    voter       TEXT    NOT NULL,                          -- anonymous per-browser token, from the client
    value       INTEGER NOT NULL CHECK (value IN (-1, 1)), -- dislike / like
    updated_at  TEXT    NOT NULL DEFAULT (datetime('now')),
    PRIMARY KEY (question_id, voter)                       -- re-vote overwrites, never duplicates
);

CREATE TABLE question_suggestion (                        -- "add this question" (mirrors suggestion in 0003)
    id         INTEGER PRIMARY KEY,
    text       TEXT NOT NULL,
    text_norm  TEXT NOT NULL UNIQUE,                       -- dedupe; a repeat submit bumps count
    category   TEXT NOT NULL DEFAULT '',
    note       TEXT NOT NULL DEFAULT '',
    count      INTEGER NOT NULL DEFAULT 1,
    status     TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','accepted','rejected')),
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    updated_at TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE INDEX idx_question_suggestion_status ON question_suggestion(status, count DESC);
