package game

import (
	"encoding/json"
	"testing"
)

func startedHopper(t *testing.T, n int) (*hopperGame, *fakeOutbox) {
	t.Helper()
	seats := make([]int, n)
	for i := range seats {
		seats[i] = i
	}
	fo := newFakeOutbox(seats...)
	g := newHopperGame(fo, 0).(*hopperGame)
	for i := 0; i < n; i++ {
		g.AddPlayer("p", "")
	}
	raw, _ := json.Marshal(map[string]any{"t": MsgStart})
	g.Command(0, true, raw)
	return g, fo
}

func progress(g *hopperGame, seat, lvl, h, score, lives int, fin, dead bool) {
	raw, _ := json.Marshal(map[string]any{
		"t": hopMsgProgress, "lvl": lvl, "h": h, "score": score, "lives": lives, "fin": fin, "dead": dead,
	})
	g.Command(seat, false, raw)
}

func TestHopperStartBumpsGenAndPlays(t *testing.T) {
	g, _ := startedHopper(t, 2)
	if g.phase != hopPlay {
		t.Fatalf("phase %q, want play", g.phase)
	}
	if g.gen != 1 {
		t.Fatalf("gen %d, want 1 after first start", g.gen)
	}
	for s, p := range g.players {
		if p.lives != hopStartLives || p.score != 0 || p.fin || p.dead {
			t.Fatalf("seat %d not reset: %+v", s, p)
		}
	}
}

func TestHopperProgressUpdatesRace(t *testing.T) {
	g, _ := startedHopper(t, 2)
	progress(g, 0, 2, 3, 150, 2, false, false)
	var me hopRaceDTO
	for _, r := range g.snapshot().Race {
		if r.S == 0 {
			me = r
		}
	}
	if me.Level != 2 || me.Homes != 3 || me.Score != 150 || me.Lives != 2 {
		t.Fatalf("race line not updated: %+v", me)
	}
}

func TestHopperProgressIgnoredOutsidePlay(t *testing.T) {
	g, _ := startedHopper(t, 2)
	g.phase = hopLobby
	progress(g, 0, 4, 5, 999, 1, false, false)
	if g.players[0].score != 0 {
		t.Fatalf("progress should be ignored in lobby, score=%d", g.players[0].score)
	}
}

func TestHopperOverWhenAllDoneAndWinnerByScore(t *testing.T) {
	g, _ := startedHopper(t, 2)
	progress(g, 0, 1, 2, 120, 0, false, true) // seat 0 dies with 120
	if g.phase != hopPlay {
		t.Fatalf("one player still racing; should not be over yet")
	}
	progress(g, 1, 4, 5, 300, 3, true, false) // seat 1 finishes with 300
	if g.phase != hopOver {
		t.Fatalf("all done: phase %q, want over", g.phase)
	}
	if g.winner != 1 {
		t.Fatalf("higher score should win: winner %d, want 1", g.winner)
	}
	if !g.players[1].fin || g.players[1].wins != 1 {
		t.Fatalf("finisher should tally a win: %+v", g.players[1])
	}
}

func restart(g *hopperGame, seat int, isHost bool) {
	raw, _ := json.Marshal(map[string]any{"t": MsgRestart})
	g.Command(seat, isHost, raw)
}

// A solo host clicking "Play again" from their game-over screen may send restart
// before their own "dead" progress lands, so the server still sees the round as
// live. The restart must end the round and reseed, not be dropped.
func TestHopperRestartDuringPlaySoloReseeds(t *testing.T) {
	g, _ := startedHopper(t, 1)
	gen := g.gen
	restart(g, 0, true) // host clicks before any "dead" progress arrives
	if g.phase != hopPlay {
		t.Fatalf("solo restart should start a fresh game: phase %q, want play", g.phase)
	}
	if g.gen == gen {
		t.Fatalf("restart should bump gen to reseed the round")
	}
	if p := g.players[0]; p.dead || p.lives != hopStartLives {
		t.Fatalf("restarted seat should be fresh: %+v", p)
	}
}

// A restart from a dead host must not abort a round where another seat is still
// racing.
func TestHopperRestartDuringPlayIgnoredWhileOthersRace(t *testing.T) {
	g, _ := startedHopper(t, 2)
	gen := g.gen
	progress(g, 0, 1, 0, 50, 0, false, true) // seat 0 out of lives
	restart(g, 0, true)                      // host clicks Play again
	if g.phase != hopPlay {
		t.Fatalf("seat 1 still racing; round must stay live: phase %q", g.phase)
	}
	if g.gen != gen {
		t.Fatalf("round must not reseed while another seat races")
	}
}

func TestHopperGoneSeatDoesNotBlockOver(t *testing.T) {
	g, _ := startedHopper(t, 2)
	g.Dropped(1) // seat 1's socket dropped, seat held
	progress(g, 0, 5, 5, 200, 2, true, false)
	if g.phase != hopOver {
		t.Fatalf("a gone seat should not block the finish: phase %q", g.phase)
	}
	if g.winner != 0 {
		t.Fatalf("winner %d, want 0", g.winner)
	}
}
