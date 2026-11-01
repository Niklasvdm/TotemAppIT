package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Question is one conversation prompt in the catalogue. Text is carried per
// language (English is seeded first; it/nl fill in on a later translation pass),
// exactly as an animal carries its translations.
type Question struct {
	ID       int64
	Slug     string
	Category string
	Depth    string
	TextEN   string
	TextIT   string
	TextNL   string
	Status   string
}

// QuestionFilter narrows a catalogue read. Empty fields mean "any".
type QuestionFilter struct {
	Category string // one of the category set, or "" for all
	Depth    string // light|medium|deep, or "" for all
	Status   string // active|hidden, or "" for all
}

// QuestionSuggestion is a community "add this question" submission, deduplicated
// by a normalized text with a running count (mirrors Suggestion).
type QuestionSuggestion struct {
	ID        int64
	Text      string
	Category  string
	Note      string
	Count     int
	Status    string
	CreatedAt string
	UpdatedAt string
}

// QuestionStat is a question with its aggregated like/dislike tally, for the
// moderation "which prompts land badly" view.
type QuestionStat struct {
	Slug     string
	Category string
	TextEN   string
	Likes    int
	Dislikes int
	Net      int // likes - dislikes
}

// ValidQuestionCategory reports whether c is an accepted category. The same set
// is enforced by a CHECK constraint in migration 0005 (defence in depth).
func ValidQuestionCategory(c string) bool {
	switch c {
	// Personal piles.
	case "icebreaker", "getting-to-know-you", "deep", "relationship", "know-yourself", "playful":
		return true
	// Topic piles.
	case "science-tech", "society-history", "culture", "big-questions":
		return true
	// Adult (18+) tier.
	case "intimate":
		return true
	default:
		return false
	}
}

// ValidQuestionDepth reports whether d is an accepted depth.
func ValidQuestionDepth(d string) bool {
	switch d {
	case "light", "medium", "deep":
		return true
	default:
		return false
	}
}

// VoteValue maps the API's "like"/"dislike" to the stored +1/-1, reporting
// false for anything else.
func VoteValue(s string) (int, bool) {
	switch s {
	case "like":
		return 1, true
	case "dislike":
		return -1, true
	default:
		return 0, false
	}
}

// ListQuestions returns catalogue questions matching the filter, ordered by
// slug for a stable result. It is used both by the GET endpoint and by totemd to
// build the in-memory deck the running game draws from.
func (s *Store) ListQuestions(ctx context.Context, f QuestionFilter) ([]Question, error) {
	q := `SELECT id, slug, category, depth, text_en, text_it, text_nl, status FROM question`
	var where []string
	var args []any
	if f.Category != "" {
		where = append(where, "category = ?")
		args = append(args, f.Category)
	}
	if f.Depth != "" {
		where = append(where, "depth = ?")
		args = append(args, f.Depth)
	}
	if f.Status != "" {
		where = append(where, "status = ?")
		args = append(args, f.Status)
	}
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY slug"

	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list questions: %w", err)
	}
	defer rows.Close()

	var out []Question
	for rows.Next() {
		var x Question
		if err := rows.Scan(&x.ID, &x.Slug, &x.Category, &x.Depth, &x.TextEN, &x.TextIT, &x.TextNL, &x.Status); err != nil {
			return nil, fmt.Errorf("scan question: %w", err)
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// AddQuestionVote records a like (+1) or dislike (-1) for the question named by
// slug, from an anonymous per-browser voter token. Re-voting overwrites the same
// (question, voter) row. Returns ErrNotFound if slug names no question, so votes
// can't be seeded for arbitrary strings.
func (s *Store) AddQuestionVote(ctx context.Context, slug, voter string, value int) error {
	if value != 1 && value != -1 {
		return fmt.Errorf("invalid vote value %d", value)
	}
	if strings.TrimSpace(voter) == "" {
		return errors.New("empty voter")
	}
	var qid int64
	err := s.DB.QueryRowContext(ctx, `SELECT id FROM question WHERE slug = ?`, slug).Scan(&qid)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("resolve question %s: %w", slug, err)
	}
	_, err = s.DB.ExecContext(ctx, `
		INSERT INTO question_vote (question_id, voter, value) VALUES (?, ?, ?)
		ON CONFLICT(question_id, voter) DO UPDATE SET value = excluded.value, updated_at = datetime('now')`,
		qid, voter, value)
	if err != nil {
		return fmt.Errorf("add question vote: %w", err)
	}
	return nil
}

// AddQuestionSuggestion records a "suggest a question" submission. A repeat of
// the same text (case/space-insensitive) bumps the count. Text/category/note are
// validated by the caller; the SQL is parameterized regardless.
func (s *Store) AddQuestionSuggestion(ctx context.Context, text, category, note string) error {
	norm := normName(text)
	if norm == "" {
		return errors.New("empty suggestion text")
	}
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO question_suggestion (text, text_norm, category, note) VALUES (?, ?, ?, ?)
		ON CONFLICT(text_norm) DO UPDATE SET count = count + 1, updated_at = datetime('now')`,
		strings.TrimSpace(text), norm, category, note)
	if err != nil {
		return fmt.Errorf("add question suggestion: %w", err)
	}
	return nil
}

// ListQuestionSuggestions returns suggestions with the given status (most-asked
// first). An empty status returns every suggestion.
func (s *Store) ListQuestionSuggestions(ctx context.Context, status string) ([]QuestionSuggestion, error) {
	q := `SELECT id, text, category, note, count, status, created_at, updated_at FROM question_suggestion`
	var args []any
	if status != "" {
		q += ` WHERE status = ?`
		args = append(args, status)
	}
	q += ` ORDER BY count DESC, updated_at DESC`

	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list question suggestions: %w", err)
	}
	defer rows.Close()

	var out []QuestionSuggestion
	for rows.Next() {
		var x QuestionSuggestion
		if err := rows.Scan(&x.ID, &x.Text, &x.Category, &x.Note, &x.Count, &x.Status, &x.CreatedAt, &x.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan question suggestion: %w", err)
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// SetQuestionSuggestionStatus updates one suggestion's status; false if no row
// matched the id.
func (s *Store) SetQuestionSuggestionStatus(ctx context.Context, id int64, status string) (bool, error) {
	return s.setStatus(ctx, "question_suggestion", id, status)
}

// ListLowRatedQuestions returns questions that have received at least one vote,
// worst net score first, so a reviewer can spot prompts that land badly. Only
// questions with votes are included.
func (s *Store) ListLowRatedQuestions(ctx context.Context, limit int) ([]QuestionStat, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT q.slug, q.category, q.text_en,
		       SUM(CASE WHEN v.value = 1 THEN 1 ELSE 0 END)  AS likes,
		       SUM(CASE WHEN v.value = -1 THEN 1 ELSE 0 END) AS dislikes
		FROM question q JOIN question_vote v ON v.question_id = q.id
		GROUP BY q.id
		ORDER BY (SUM(v.value)) ASC, dislikes DESC
		LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("list low-rated questions: %w", err)
	}
	defer rows.Close()

	var out []QuestionStat
	for rows.Next() {
		var x QuestionStat
		if err := rows.Scan(&x.Slug, &x.Category, &x.TextEN, &x.Likes, &x.Dislikes); err != nil {
			return nil, fmt.Errorf("scan question stat: %w", err)
		}
		x.Net = x.Likes - x.Dislikes
		out = append(out, x)
	}
	return out, rows.Err()
}
