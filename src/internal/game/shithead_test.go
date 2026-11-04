package game

import (
	"encoding/json"
	"testing"
)

func startedShithead(t *testing.T, n int, seed uint64) (*shitheadGame, *fakeOutbox) {
	t.Helper()
	seats := make([]int, n)
	for i := range seats {
		seats[i] = i
	}
	fo := newFakeOutbox(seats...)
	g := newShitheadGame(fo, seed).(*shitheadGame)
	for i := 0; i < n; i++ {
		g.AddPlayer("p", "")
	}
	raw, _ := json.Marshal(map[string]any{"t": shMsgStart})
	g.Command(0, true, raw)
	if g.phase != shPlay {
		t.Fatalf("after start: phase %q", g.phase)
	}
	return g, fo
}

func TestShitheadDealStacksScaleWithPlayers(t *testing.T) {
	for _, tc := range []struct{ n, stack int }{{2, 5}, {3, 4}, {4, 3}, {6, 3}} {
		g, _ := startedShithead(t, tc.n, 1)
		p := g.players[0]
		if len(p.down) != tc.stack || len(p.up) != tc.stack || len(p.hand) != tc.stack {
			t.Fatalf("%d players: stacks down=%d up=%d hand=%d, want %d", tc.n, len(p.down), len(p.up), len(p.hand), tc.stack)
		}
	}
}

func TestShitheadPlayableRank(t *testing.T) {
	g, _ := startedShithead(t, 2, 1)
	cases := []struct {
		pile []int
		rank int
		want bool
	}{
		{[]int{}, 3, true},         // empty base: anything
		{[]int{8}, 5, false},       // must be >= 8
		{[]int{8}, 9, true},        // higher ok
		{[]int{8}, 2, true},        // 2 always
		{[]int{8}, 10, true},       // 10 always
		{[]int{8}, 11, true},       // J always
		{[]int{5, 7}, 4, true},     // after 7 on a 5: <=5
		{[]int{5, 7}, 5, true},     // equal ok
		{[]int{5, 7}, 6, false},    // above the 5: no
		{[]int{5, 7}, 7, true},     // a 7 answers a 7
		{[]int{5, 11}, 5, true},    // J copies the 5 -> need >=5
		{[]int{5, 11}, 4, false},   // below the copied 5
		{[]int{5, 7, 11}, 4, true}, // J copies the 7 -> <= the 5 under it
		{[]int{5, 7, 11}, 6, false},
	}
	for _, c := range cases {
		g.pile = c.pile
		if got := g.playableRank(c.rank); got != c.want {
			t.Errorf("pile %v rank %d: playable=%v want %v", c.pile, c.rank, got, c.want)
		}
	}
}

func TestShitheadTenBurnsAndGoesAgain(t *testing.T) {
	g, _ := startedShithead(t, 2, 1)
	g.cur, g.pile = 0, []int{5}
	g.players[0].hand = []int{10, 3}
	g.play(0, []int{10})
	if len(g.pile) != 0 {
		t.Fatalf("10 should burn the pile, got %v", g.pile)
	}
	if !g.isTurn(0) || !g.again {
		t.Fatalf("burn should let the same player go again (cur seat %d again %v)", g.order[g.cur], g.again)
	}
}

func TestShitheadFourOfAKindBurnsWithJack(t *testing.T) {
	g, _ := startedShithead(t, 2, 1)
	g.cur, g.pile = 0, []int{5, 5, 5} // three fives already down
	g.players[0].hand = []int{11, 2}  // a jack copies the 5 -> four of a kind
	g.play(0, []int{11})
	if len(g.pile) != 0 {
		t.Fatalf("3 fives + a jack should burn, pile=%v", g.pile)
	}
}

func TestShitheadFourTensWinsInstantly(t *testing.T) {
	g, _ := startedShithead(t, 3, 1)
	g.cur, g.pile = 0, []int{}
	g.players[0].hand = []int{10, 10, 10, 10, 4}
	g.play(0, []int{10, 10, 10, 10})
	if g.phase != shOver || g.winner != 0 {
		t.Fatalf("four 10s should win instantly: phase %q winner %d", g.phase, g.winner)
	}
}

func TestShitheadEightReversesDirection(t *testing.T) {
	g, _ := startedShithead(t, 3, 1)
	g.cur, g.pile, g.dir = 0, []int{}, 1
	g.players[0].hand = []int{8, 4}
	g.play(0, []int{8})
	if g.dir != -1 {
		t.Fatalf("an 8 should reverse direction, dir=%d", g.dir)
	}
}

func TestShitheadPickupTakesPile(t *testing.T) {
	g, _ := startedShithead(t, 2, 1)
	g.cur, g.pile = 0, []int{5, 6, 7}
	before := len(g.players[0].hand)
	g.pickup(0)
	if len(g.pile) != 0 || len(g.players[0].hand) != before+3 {
		t.Fatalf("pickup should move the pile into hand: pile=%v hand+%d", g.pile, len(g.players[0].hand)-before)
	}
	if g.isTurn(0) {
		t.Fatal("pickup should pass the turn")
	}
}

func TestShitheadLastWithCardsIsShithead(t *testing.T) {
	g, _ := startedShithead(t, 2, 1)
	g.deck = nil // no refill, so an emptied hand finishes
	g.cur, g.pile = 0, []int{}
	g.players[0].hand, g.players[0].up, g.players[0].down = []int{14}, nil, nil
	g.players[1].hand = []int{3}
	g.play(0, []int{14})
	if g.phase != shOver || g.loser != 1 {
		t.Fatalf("seat 1 should be the shithead: phase %q loser %d", g.phase, g.loser)
	}
	if !g.players[0].finished || g.players[0].place != 1 {
		t.Fatalf("seat 0 should have finished first: fin=%v place=%d", g.players[0].finished, g.players[0].place)
	}
}
