-- The question categories grew beyond the original six (topic categories plus an
-- adult 'intimate' tier), and will keep evolving. SQLite cannot alter a CHECK
-- constraint in place, so rebuild the table without the category CHECK: category
-- validity is now enforced in code (store.ValidQuestionCategory). depth and
-- status keep their CHECKs. Ids are preserved, so question_vote rows survive.
--
-- NOTE: the runner splits on ';' and strips '--' comments; no statement may hold
-- a ';' inside a string literal.

CREATE TABLE question_new (
    id         INTEGER PRIMARY KEY,
    slug       TEXT UNIQUE NOT NULL,
    category   TEXT NOT NULL,
    depth      TEXT NOT NULL CHECK (depth IN ('light','medium','deep')),
    text_en    TEXT NOT NULL DEFAULT '',
    text_it    TEXT NOT NULL DEFAULT '',
    text_nl    TEXT NOT NULL DEFAULT '',
    status     TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active','hidden')),
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    updated_at TEXT NOT NULL DEFAULT (datetime('now'))
);

INSERT INTO question_new (id, slug, category, depth, text_en, text_it, text_nl, status, created_at, updated_at)
    SELECT id, slug, category, depth, text_en, text_it, text_nl, status, created_at, updated_at FROM question;

DROP TABLE question;

ALTER TABLE question_new RENAME TO question;

CREATE INDEX idx_question_category ON question(status, category, depth);
