package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func newQuestionStore(t *testing.T) (*Store, context.Context) {
	t.Helper()
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "totem.db"), testKey)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	if err := s.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	seed := []struct{ slug, cat, depth, en string }{
		{"q1", "icebreaker", "light", "First"},
		{"q2", "deep", "deep", "Second"},
	}
	for _, q := range seed {
		if _, err := s.DB.ExecContext(ctx,
			`INSERT INTO question(slug, category, depth, text_en) VALUES (?, ?, ?, ?)`,
			q.slug, q.cat, q.depth, q.en); err != nil {
			t.Fatalf("seed question %s: %v", q.slug, err)
		}
	}
	return s, ctx
}

func TestListQuestionsFilter(t *testing.T) {
	s, ctx := newQuestionStore(t)
	all, err := s.ListQuestions(ctx, QuestionFilter{})
	if err != nil || len(all) != 2 {
		t.Fatalf("list all: %v, n=%d", err, len(all))
	}
	deep, err := s.ListQuestions(ctx, QuestionFilter{Category: "deep"})
	if err != nil || len(deep) != 1 || deep[0].Slug != "q2" {
		t.Fatalf("filter deep: %v, %+v", err, deep)
	}
}

func TestAddQuestionVoteUpsertAndNotFound(t *testing.T) {
	s, ctx := newQuestionStore(t)

	if err := s.AddQuestionVote(ctx, "q1", "voterA", 1); err != nil {
		t.Fatalf("first vote: %v", err)
	}
	// re-vote by the same voter overwrites rather than duplicating
	if err := s.AddQuestionVote(ctx, "q1", "voterA", -1); err != nil {
		t.Fatalf("revote: %v", err)
	}
	s.AddQuestionVote(ctx, "q1", "voterB", -1) //nolint:errcheck

	stats, err := s.ListLowRatedQuestions(ctx, 10)
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if len(stats) != 1 || stats[0].Slug != "q1" {
		t.Fatalf("stats = %+v", stats)
	}
	if stats[0].Likes != 0 || stats[0].Dislikes != 2 || stats[0].Net != -2 {
		t.Fatalf("tally wrong: %+v", stats[0])
	}

	if err := s.AddQuestionVote(ctx, "nope", "voterA", 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown slug: want ErrNotFound, got %v", err)
	}
	if err := s.AddQuestionVote(ctx, "q1", "voterA", 5); err == nil {
		t.Fatal("invalid value accepted")
	}
}

func TestQuestionSuggestionDedupeAndStatus(t *testing.T) {
	s, ctx := newQuestionStore(t)

	if err := s.AddQuestionSuggestion(ctx, "What matters most?", "deep", ""); err != nil {
		t.Fatalf("suggest: %v", err)
	}
	// a case/space variant dedupes and bumps the count
	if err := s.AddQuestionSuggestion(ctx, "what   matters most?", "deep", ""); err != nil {
		t.Fatalf("suggest again: %v", err)
	}
	items, err := s.ListQuestionSuggestions(ctx, "pending")
	if err != nil || len(items) != 1 {
		t.Fatalf("list: %v, n=%d", err, len(items))
	}
	if items[0].Count != 2 {
		t.Fatalf("count = %d, want 2", items[0].Count)
	}

	ok, err := s.SetQuestionSuggestionStatus(ctx, items[0].ID, "accepted")
	if err != nil || !ok {
		t.Fatalf("set status: %v, ok=%v", err, ok)
	}
	if left, _ := s.ListQuestionSuggestions(ctx, "pending"); len(left) != 0 {
		t.Fatalf("still pending after accept: %d", len(left))
	}
}
