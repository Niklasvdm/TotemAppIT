package ingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"

	"github.com/Niklasvdm/TotemAppIT/internal/store"
)

// SourceQuestion mirrors one record in data/questions.json.
type SourceQuestion struct {
	Slug     string `json:"slug"`
	Category string `json:"category"`
	Depth    string `json:"depth"`
	TextEN   string `json:"text_en"`
	TextIT   string `json:"text_it"`
	TextNL   string `json:"text_nl"`
}

// questionsFile is the shape of data/questions.json: a credited wrapper around
// the questions array (the _source note records the upstream attribution).
type questionsFile struct {
	Source    string           `json:"_source"`
	Questions []SourceQuestion `json:"questions"`
}

// QuestionStats summarises what was loaded.
type QuestionStats struct {
	Questions int
}

// MergeQuestionsFile reads questions.json at path and merges it into s (see
// MergeQuestions).
func MergeQuestionsFile(ctx context.Context, s *store.Store, path string) (QuestionStats, error) {
	qs, err := readQuestions(path)
	if err != nil {
		return QuestionStats{}, err
	}
	return MergeQuestions(ctx, s.DB, qs)
}

// LoadQuestionsFile reads questions.json at path and loads it into s. When force
// is false it refuses to run against a non-empty catalogue.
func LoadQuestionsFile(ctx context.Context, s *store.Store, path string, force bool) (QuestionStats, error) {
	qs, err := readQuestions(path)
	if err != nil {
		return QuestionStats{}, err
	}
	return LoadQuestions(ctx, s.DB, qs, force)
}

func readQuestions(path string) ([]SourceQuestion, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var f questionsFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return f.Questions, nil
}

// LoadQuestions inserts questions into db in a single transaction. With force it
// first clears the question table (cascade-wipes votes); without it, it errors
// if any question exists.
func LoadQuestions(ctx context.Context, db *sql.DB, questions []SourceQuestion, force bool) (QuestionStats, error) {
	var count int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM question`).Scan(&count); err != nil {
		return QuestionStats{}, fmt.Errorf("count questions: %w", err)
	}
	if count > 0 && !force {
		return QuestionStats{}, fmt.Errorf("catalogue already has %d questions (pass force to replace)", count)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return QuestionStats{}, err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit

	if force {
		if _, err := tx.ExecContext(ctx, `DELETE FROM question`); err != nil {
			return QuestionStats{}, fmt.Errorf("clear questions: %w", err)
		}
	}

	st := QuestionStats{}
	for _, q := range questions {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO question(slug, category, depth, text_en, text_it, text_nl) VALUES (?, ?, ?, ?, ?, ?)`,
			q.Slug, q.Category, q.Depth, q.TextEN, q.TextIT, q.TextNL); err != nil {
			return QuestionStats{}, fmt.Errorf("insert question %s: %w", q.Slug, err)
		}
		st.Questions++
	}

	if err := tx.Commit(); err != nil {
		return QuestionStats{}, fmt.Errorf("commit: %w", err)
	}
	return st, nil
}

// MergeQuestions idempotently upserts questions by slug WITHOUT clearing the
// table, so it is the safe way to add or edit questions on a live database:
// existing question ids are preserved, so votes (question_vote.question_id)
// survive, unlike a force reload which cascade-wipes them.
func MergeQuestions(ctx context.Context, db *sql.DB, questions []SourceQuestion) (QuestionStats, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return QuestionStats{}, err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit

	st := QuestionStats{}
	for _, q := range questions {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO question(slug, category, depth, text_en, text_it, text_nl) VALUES (?, ?, ?, ?, ?, ?)
			 ON CONFLICT(slug) DO UPDATE SET
			   category = excluded.category, depth = excluded.depth,
			   text_en = excluded.text_en, text_it = excluded.text_it, text_nl = excluded.text_nl,
			   updated_at = datetime('now')`,
			q.Slug, q.Category, q.Depth, q.TextEN, q.TextIT, q.TextNL); err != nil {
			return QuestionStats{}, fmt.Errorf("upsert question %s: %w", q.Slug, err)
		}
		st.Questions++
	}

	if err := tx.Commit(); err != nil {
		return QuestionStats{}, fmt.Errorf("commit: %w", err)
	}
	return st, nil
}
