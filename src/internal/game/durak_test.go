package game

import (
	"encoding/json"
	"testing"
)

func startedDurak(t *testing.T, n int, seed uint64) (*durakGame, *fakeOutbox) {
	t.Helper()
	seats := make([]int, n)
	for i := range seats {
		seats[i] = i
	}
	fo := newFakeOutbox(seats...)
	g := newDurakGame(fo, seed).(*durakGame)
	for i := 0; i < n; i++ {
		g.AddPlayer("p", "")
	}
	raw, _ := json.Marshal(map[string]any{"t": duMsgStart})
	g.Command(0, true, raw)
	if g.phase != duPlay {
		t.Fatalf("after start: phase %q", g.phase)
	}
	return g, fo
}

func TestDurakDealScalesAndHands(t *testing.T) {
	for _, tc := range []struct{ n, decks int }{{2, 1}, {6, 1}, {7, 2}, {12, 2}} {
		g, _ := startedDurak(t, tc.n, 1)
		if g.numDecks != tc.decks {
			t.Fatalf("%d players: %d decks, want %d", tc.n, g.numDecks, tc.decks)
		}
		for _, s := range g.order {
			if len(g.players[s].hand) != 6 {
				t.Fatalf("%d players: seat %d has %d cards, want 6", tc.n, s, len(g.players[s].hand))
			}
		}
		if g.trump < 0 || g.trump > 3 {
			t.Fatalf("trump suit out of range: %d", g.trump)
		}
	}
}

func TestDurakBeats(t *testing.T) {
	g, _ := startedDurak(t, 2, 1)
	g.trump = 0
	cases := []struct {
		d, a duCard
		want bool
	}{
		{duCard{7, 1}, duCard{6, 1}, true},   // same suit, higher
		{duCard{6, 1}, duCard{7, 1}, false},  // same suit, lower
		{duCard{6, 0}, duCard{14, 1}, true},  // trump beats non-trump
		{duCard{6, 1}, duCard{14, 0}, false}, // non-trump cannot beat trump
		{duCard{7, 0}, duCard{6, 0}, true},   // higher trump beats trump
		{duCard{6, 0}, duCard{7, 0}, false},  // lower trump
		{duCard{7, 1}, duCard{6, 2}, false},  // different non-trump suits
	}
	for _, c := range cases {
		if got := g.beats(c.d, c.a); got != c.want {
			t.Errorf("beats(%v,%v)=%v want %v (trump %d)", c.d, c.a, got, c.want, g.trump)
		}
	}
}

func TestDurakBeatOffRotates(t *testing.T) {
	g, _ := startedDurak(t, 2, 1)
	g.trump = 3
	g.attacker, g.defender = 0, 1
	g.atk, g.def = nil, nil
	g.players[0].hand = []duCard{{6, 0}}
	g.players[1].hand = []duCard{{7, 0}}
	g.deck = make([]duCard, 20) // plenty to refill
	for i := range g.deck {
		g.deck[i] = duCard{R: 6, S: 1}
	}

	g.attack(0, []duCard{{6, 0}})
	if len(g.atk) != 1 {
		t.Fatalf("attack: atk=%v", g.atk)
	}
	g.defend(1, 0, duCard{7, 0})
	if g.def[0].R != 7 {
		t.Fatalf("defend: def=%v", g.def)
	}
	g.done(0)
	if len(g.atk) != 0 {
		t.Fatalf("done should beat off the table, atk=%v", g.atk)
	}
	if g.atkSeat() != 1 { // the defender becomes the next attacker
		t.Fatalf("after beat-off, attacker should be seat 1, got %d", g.atkSeat())
	}
	if len(g.players[0].hand) != 6 || len(g.players[1].hand) != 6 {
		t.Fatalf("both hands should refill to 6: %d / %d", len(g.players[0].hand), len(g.players[1].hand))
	}
}

func TestDurakThrowInNeedsRankOnTable(t *testing.T) {
	g, _ := startedDurak(t, 3, 1)
	g.trump = 3
	g.attacker, g.defender = 0, 1
	g.atk, g.def = nil, nil
	g.players[0].hand = []duCard{{9, 0}}
	g.players[1].hand = make([]duCard, 6) // big enough to not cap maxAtk
	g.players[2].hand = []duCard{{10, 1}, {9, 1}}

	g.attack(0, []duCard{{9, 0}})
	g.attack(2, []duCard{{10, 1}}) // rank 10 not on the table -> rejected
	if len(g.atk) != 1 {
		t.Fatalf("off-rank throw-in should be rejected, atk=%v", g.atk)
	}
	g.attack(2, []duCard{{9, 1}}) // rank 9 is on the table -> ok
	if len(g.atk) != 2 {
		t.Fatalf("matching-rank throw-in should be accepted, atk=%v", g.atk)
	}
}

func TestDurakTransferPassesDefence(t *testing.T) {
	g, _ := startedDurak(t, 3, 1)
	g.trump = 3
	g.attacker, g.defender = 0, 1
	g.atk, g.def = nil, nil
	g.players[0].hand = []duCard{{8, 0}}
	g.players[1].hand = []duCard{{8, 1}, {14, 3}}
	g.players[2].hand = make([]duCard, 6)

	g.attack(0, []duCard{{8, 0}})
	g.transfer(1, duCard{8, 1})
	if g.defSeat() != 2 {
		t.Fatalf("transfer should move the defender to seat 2, got %d", g.defSeat())
	}
	if len(g.atk) != 2 || g.atk[1].R != 8 {
		t.Fatalf("transfer should add a same-rank attack: %v", g.atk)
	}
	if hasCard(g.players[1].hand, duCard{8, 1}) >= 0 {
		t.Fatalf("transferred card should leave the hand")
	}
}

func TestDurakTakePicksUpAndSkips(t *testing.T) {
	g, _ := startedDurak(t, 2, 1)
	g.trump = 3
	g.attacker, g.defender = 0, 1
	g.atk, g.def = nil, nil
	g.players[0].hand = []duCard{{6, 0}}
	g.players[1].hand = []duCard{{14, 2}}
	g.deck = make([]duCard, 20)
	for i := range g.deck {
		g.deck[i] = duCard{R: 6, S: 1}
	}

	g.attack(0, []duCard{{6, 0}})
	g.take(1)
	if hasCard(g.players[1].hand, duCard{6, 0}) < 0 {
		t.Fatalf("take should move the table into the defender's hand")
	}
	if len(g.atk) != 0 {
		t.Fatalf("take should clear the table, atk=%v", g.atk)
	}
	if g.atkSeat() != 0 { // defender was skipped; seat 0 attacks again
		t.Fatalf("after a take the next attacker should be seat 0, got %d", g.atkSeat())
	}
}

func TestDurakLastWithCardsIsDurak(t *testing.T) {
	g, _ := startedDurak(t, 2, 1)
	g.deck = nil
	g.attacker, g.defender = 0, 1
	g.players[0].hand = nil
	g.players[1].hand = []duCard{{6, 0}}
	g.beginBout(0)
	if g.phase != duOver || g.loser != 1 {
		t.Fatalf("seat 1 should be the durak: phase %q loser %d", g.phase, g.loser)
	}
	if !g.players[0].out {
		t.Fatalf("seat 0 emptied their hand and should be out")
	}
}

// armTransfer forces a position that is legal to transfer in the perevodnoy
// variant: one undefended attack, and the defender holding a matching rank.
func armTransfer(g *durakGame) int {
	def := g.defSeat()
	g.atk = []duCard{{R: 7, S: 0}}
	g.def = []duCard{{R: 0, S: 0}}
	g.players[def].hand = []duCard{{R: 7, S: 3}, {R: 9, S: 1}}
	return def
}

func TestDurakTransferFlagGatesPerevodnoy(t *testing.T) {
	// Same armed position: enabled for "durak", refused for "durak-classic".
	gx := newDurakGame(nil, 1).(*durakGame)
	if !gx.allowXfer {
		t.Fatal("durak should enable transfer")
	}
	gc := newDurakClassicGame(nil, 1).(*durakGame)
	if gc.allowXfer {
		t.Fatal("durak-classic should disable transfer")
	}

	for _, tc := range []struct {
		name string
		g    *durakGame
		want bool
	}{{"transfer", gx, true}, {"classic", gc, false}} {
		g := tc.g
		g.phase = duPlay
		g.players = map[int]*duPlayer{}
		g.order = nil
		for s := 0; s < 3; s++ {
			g.players[s] = &duPlayer{name: "p", hand: []duCard{{R: 10, S: 2}, {R: 11, S: 2}}}
			g.order = append(g.order, s)
		}
		g.attacker, g.defender = 0, 1
		def := armTransfer(g)
		if got := g.canTransfer(def); got != tc.want {
			t.Fatalf("%s: canTransfer = %v, want %v", tc.name, got, tc.want)
		}
		// transfer() must also no-op in classic: the defender keeps their matching card.
		before := len(g.players[def].hand)
		g.transfer(def, duCard{R: 7, S: 3})
		moved := before != len(g.players[def].hand)
		if moved != tc.want {
			t.Fatalf("%s: transfer moved a card = %v, want %v", tc.name, moved, tc.want)
		}
	}
}
