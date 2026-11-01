package game

import (
	"encoding/json"
	"testing"
)

func qLast(t *testing.T, f *fakeOutbox, seat int) qView {
	t.Helper()
	v, ok := f.last[seat].(qView)
	if !ok {
		t.Fatalf("seat %d has no qView", seat)
	}
	return v
}

func qCmd(t *testing.T, g *questionsGame, seat int, host bool, m map[string]any) {
	t.Helper()
	b, _ := json.Marshal(m)
	g.Command(seat, host, b)
}

func testDeck() []QuestionCard {
	return []QuestionCard{
		{Slug: "a1", Category: "icebreaker", Depth: "light", TextEN: "A1"},
		{Slug: "a2", Category: "icebreaker", Depth: "light", TextEN: "A2"},
		{Slug: "d1", Category: "deep", Depth: "deep", TextEN: "D1"},
	}
}

func startedQuestions(t *testing.T, seed uint64) (*questionsGame, *fakeOutbox) {
	t.Helper()
	SetQuestionDeck(testDeck())
	fo := newFakeOutbox(0, 1)
	g := newQuestionsGame(fo, seed).(*questionsGame)
	g.AddPlayer("p0", "")
	g.AddPlayer("p1", "")
	qCmd(t, g, 0, true, map[string]any{"t": qMsgStart})
	if g.phase != qPlay {
		t.Fatalf("after start: phase %q", g.phase)
	}
	return g, fo
}

func TestQuestionsStartShowsPilesThenDraws(t *testing.T) {
	g, fo := startedQuestions(t, 1)
	v := qLast(t, fo, 0)
	// start deals nothing: the table clicks a pile for the first card.
	if v.Question != nil || v.Drawn != 0 {
		t.Fatalf("start should not deal a card: %+v", v.Question)
	}
	if v.Counts["icebreaker"] != 2 || v.Counts["deep"] != 1 {
		t.Fatalf("category counts = %+v", v.Counts)
	}
	// clicking a pile (any seat, co-op) draws and broadcasts to every seat
	qCmd(t, g, 1, false, map[string]any{"t": qMsgDraw, "category": "icebreaker"})
	v = qLast(t, fo, 0)
	if v.Question == nil || v.Drawn != 1 {
		t.Fatalf("pile draw did not deal a card: %+v", v)
	}
	if qLast(t, fo, 1).Question.Slug != v.Question.Slug {
		t.Fatal("seats disagree on the current question")
	}
}

func TestQuestionsCategoryFilter(t *testing.T) {
	g, fo := startedQuestions(t, 3)
	qCmd(t, g, 0, false, map[string]any{"t": qMsgDraw, "category": "deep"})
	v := qLast(t, fo, 0)
	if v.Filter != "deep" {
		t.Fatalf("filter = %q, want deep", v.Filter)
	}
	if v.Question.Category != "deep" || v.Question.Slug != "d1" {
		t.Fatalf("drew %+v, want the deep question", v.Question)
	}
	if v.Pool != 1 {
		t.Fatalf("pool under deep filter = %d, want 1", v.Pool)
	}
	// an unknown category falls back to "any"
	qCmd(t, g, 0, false, map[string]any{"t": qMsgDraw, "category": "bogus"})
	if qLast(t, fo, 0).Filter != "" {
		t.Fatal("bogus category should reset the filter to any")
	}
}

func TestQuestionsNoRepeatUntilExhausted(t *testing.T) {
	// A two-card deck so the whole deck is one pool: start draws one, the next
	// draw must be the OTHER card (no repeat), and a third still returns a card
	// after the pool is exhausted and reshuffled.
	SetQuestionDeck([]QuestionCard{
		{Slug: "a1", Category: "icebreaker", Depth: "light", TextEN: "A1"},
		{Slug: "a2", Category: "icebreaker", Depth: "light", TextEN: "A2"},
	})
	fo := newFakeOutbox(0)
	g := newQuestionsGame(fo, 7).(*questionsGame)
	g.AddPlayer("p0", "")
	qCmd(t, g, 0, true, map[string]any{"t": qMsgStart})
	qCmd(t, g, 0, false, map[string]any{"t": qMsgDraw})
	first := qLast(t, fo, 0).Question.Slug

	qCmd(t, g, 0, false, map[string]any{"t": qMsgDraw})
	second := qLast(t, fo, 0).Question.Slug
	if second == first {
		t.Fatalf("pool of 2 repeated %q before exhausting", second)
	}

	// third draw exhausts the pool and reshuffles (no panic, still returns one)
	qCmd(t, g, 0, false, map[string]any{"t": qMsgDraw})
	if qLast(t, fo, 0).Question == nil {
		t.Fatal("draw after exhaustion returned no question")
	}
}

func TestQuestionsStartRequiresHostAndDeck(t *testing.T) {
	SetQuestionDeck(nil) // empty deck
	fo := newFakeOutbox(0)
	g := newQuestionsGame(fo, 1).(*questionsGame)
	g.AddPlayer("p0", "")
	qCmd(t, g, 0, true, map[string]any{"t": qMsgStart})
	if g.phase != qLobby {
		t.Fatal("started with an empty deck")
	}

	SetQuestionDeck(testDeck())
	fo2 := newFakeOutbox(0, 1)
	g2 := newQuestionsGame(fo2, 1).(*questionsGame)
	g2.AddPlayer("p0", "")
	g2.AddPlayer("p1", "")
	qCmd(t, g2, 1, false, map[string]any{"t": qMsgStart}) // non-host
	if g2.phase != qLobby {
		t.Fatal("a non-host was allowed to start")
	}
}

func TestQuestionsResetToLobby(t *testing.T) {
	g, fo := startedQuestions(t, 5)
	qCmd(t, g, 0, true, map[string]any{"t": qMsgReset})
	v := qLast(t, fo, 0)
	if v.Phase != qLobby || v.Question != nil || v.Drawn != 0 {
		t.Fatalf("reset left state %+v", v)
	}
}

func TestQuestionsSFWExcludesAdult(t *testing.T) {
	SetQuestionDeck([]QuestionCard{
		{Slug: "s1", Category: "icebreaker", Depth: "light", TextEN: "S1"},
		{Slug: "x1", Category: "intimate", Depth: "deep", TextEN: "X1"},
	})
	fo := newFakeOutbox(0)
	g := newQuestionsGame(fo, 1).(*questionsGame)
	g.AddPlayer("p0", "")
	qCmd(t, g, 0, true, map[string]any{"t": qMsgStart})

	// An SFW drawer cannot pull the adult pile: no card is dealt.
	qCmd(t, g, 0, false, map[string]any{"t": qMsgDraw, "category": "intimate", "sfw": true})
	if qLast(t, fo, 0).Question != nil {
		t.Fatal("SFW draw pulled an adult card")
	}
	// A random draw under SFW never yields the adult card (only s1 is eligible).
	for i := 0; i < 8; i++ {
		qCmd(t, g, 0, false, map[string]any{"t": qMsgDraw, "category": "", "sfw": true})
		if q := qLast(t, fo, 0).Question; q != nil && q.Category == "intimate" {
			t.Fatal("random SFW draw yielded an adult card")
		}
	}
	// Without SFW, the adult pile draws fine.
	qCmd(t, g, 0, false, map[string]any{"t": qMsgDraw, "category": "intimate"})
	if q := qLast(t, fo, 0).Question; q == nil || q.Category != "intimate" {
		t.Fatalf("adult draw without SFW failed: %+v", q)
	}
}
