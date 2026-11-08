package game

import "testing"

// duoGame seats two players (seat 0 and 1), switches the lobby to Duo and starts.
func duoGame(t *testing.T, seed uint64) (*codenamesGame, *fakeOutbox) {
	t.Helper()
	fo := newFakeOutbox(0, 1)
	g := newCodenamesGame(fo, seed).(*codenamesGame)
	for i := 0; i < 2; i++ {
		if _, ok := g.AddPlayer("p", ""); !ok {
			t.Fatalf("AddPlayer %d failed", i)
		}
	}
	cnCmd(t, g, 0, true, map[string]any{"t": cnMsgMode, "mode": cnModeDuo})
	if g.mode != cnModeDuo {
		t.Fatalf("mode = %q, want duo", g.mode)
	}
	cnCmd(t, g, 0, true, map[string]any{"t": cnMsgStart})
	if g.phase != cnClue {
		t.Fatalf("after start: phase %q, want clue", g.phase)
	}
	return g, fo
}

// duoSeat is the seat sitting on side.
func (g *codenamesGame) duoSeat(side int) int {
	for s, p := range g.players {
		if p.team == side {
			return s
		}
	}
	return -1
}

// duoTile finds a hidden tile whose colour on side's key is col and, if other
// is not "", whose colour on the other side is other.
func duoTile(g *codenamesGame, side int, col, other string) int {
	for i := 0; i < cnTiles; i++ {
		if g.revealed[i] || g.duo.by[side][i] || g.duo.key[side][i] != col {
			continue
		}
		if other == "" || g.duo.key[1-side][i] == other {
			return i
		}
	}
	return -1
}

func duoClue(t *testing.T, g *codenamesGame) {
	t.Helper()
	cnCmd(t, g, g.duoSeat(g.turn), false, map[string]any{"t": cnMsgClue, "word": "x", "count": 2})
	if g.phase != cnGuess {
		t.Fatalf("clue not accepted: phase %q", g.phase)
	}
}

func duoGuess(t *testing.T, g *codenamesGame, tile int) {
	t.Helper()
	cnCmd(t, g, g.duoSeat(1-g.turn), false, map[string]any{"t": cnMsgGuess, "tile": tile})
}

func TestDuoKeyDistribution(t *testing.T) {
	g, _ := duoGame(t, 11)
	agents := 0
	for side := 0; side < 2; side++ {
		count := map[string]int{}
		for _, c := range g.duo.key[side] {
			count[c]++
		}
		if count[cnDuoAgent] != 9 || count[cnAssassin] != 3 || count[cnNeutralCol] != 13 {
			t.Fatalf("side %d: %v, want 9 agents, 3 assassins, 13 bystanders", side, count)
		}
	}
	shared := 0
	for i := 0; i < cnTiles; i++ {
		a, b := g.duo.key[0][i] == cnDuoAgent, g.duo.key[1][i] == cnDuoAgent
		if a || b {
			agents++
		}
		if a && b {
			shared++
		}
	}
	if agents != cnDuoAgents || shared != 3 {
		t.Fatalf("distinct agents %d, shared %d, want 15 and 3", agents, shared)
	}
}

func TestDuoEachSeatSeesOnlyOwnSide(t *testing.T) {
	g, fo := duoGame(t, 12)
	for _, seat := range []int{0, 1} {
		v := cnLast(t, fo, seat)
		side := g.players[seat].team
		if len(v.Key) != cnTiles || &v.Key[0] != &g.duo.key[side][0] {
			t.Fatalf("seat %d did not get its own side's key", seat)
		}
		if v.PartnerKey != nil {
			t.Fatalf("seat %d was sent the partner's key mid-game", seat)
		}
		if v.Mode != cnModeDuo || v.Timers != cnDuoTimers {
			t.Fatalf("seat %d view: mode %q timers %d", seat, v.Mode, v.Timers)
		}
	}
}

func TestDuoLobbyIsTwoPlayersOnOppositeSides(t *testing.T) {
	fo := newFakeOutbox(0, 1, 2)
	g := newCodenamesGame(fo, 1).(*codenamesGame)
	g.AddPlayer("a", "")
	g.AddPlayer("b", "")
	g.AddPlayer("c", "")
	cnCmd(t, g, 0, true, map[string]any{"t": cnMsgMode, "mode": cnModeDuo})
	if g.mode != cnModeTeams {
		t.Fatal("switched to duo with three players seated")
	}
	g.RemovePlayer(2)
	// Put both on the same team first: switching must split them.
	cnCmd(t, g, 1, false, map[string]any{"t": cnMsgSetup, "team": 0})
	cnCmd(t, g, 0, true, map[string]any{"t": cnMsgMode, "mode": cnModeDuo})
	if g.mode != cnModeDuo || g.players[0].team == g.players[1].team {
		t.Fatalf("mode %q teams %d/%d, want duo on opposite sides", g.mode, g.players[0].team, g.players[1].team)
	}
	if _, ok := g.AddPlayer("c", ""); ok {
		t.Fatal("a third player was seated in duo")
	}
	// A side that is taken cannot be joined.
	cnCmd(t, g, 1, false, map[string]any{"t": cnMsgSetup, "team": g.players[0].team})
	if g.players[0].team == g.players[1].team {
		t.Fatal("joined a side that was already taken")
	}
	// Only the host switches the mode.
	cnCmd(t, g, 1, false, map[string]any{"t": cnMsgMode, "mode": cnModeTeams})
	if g.mode != cnModeDuo {
		t.Fatal("a non-host switched the mode")
	}
}

func TestDuoAgentKeepsGuessingAndNeedsOneBeforePass(t *testing.T) {
	g, _ := duoGame(t, 13)
	turn := g.turn
	duoClue(t, g)
	cnCmd(t, g, g.duoSeat(1-turn), false, map[string]any{"t": cnMsgPass})
	if g.phase != cnGuess {
		t.Fatal("passed before making a single guess")
	}
	for i := 0; i < 3; i++ { // no count+1 limit in Duo
		duoGuess(t, g, duoTile(g, turn, cnDuoAgent, ""))
	}
	if g.phase != cnGuess || g.turn != turn || g.duoFound() != 3 {
		t.Fatalf("after 3 agents: phase %q turn %d found %d", g.phase, g.turn, g.duoFound())
	}
	// The clue-giver cannot guess their own clue.
	before := g.duoFound()
	cnCmd(t, g, g.duoSeat(turn), false, map[string]any{"t": cnMsgGuess, "tile": duoTile(g, turn, cnDuoAgent, "")})
	if g.duoFound() != before {
		t.Fatal("the clue-giver revealed a tile")
	}
	cnCmd(t, g, g.duoSeat(1-turn), false, map[string]any{"t": cnMsgPass})
	if g.phase != cnClue || g.turn != 1-turn || g.duo.timers != cnDuoTimers-1 {
		t.Fatalf("after pass: phase %q turn %d timers %d", g.phase, g.turn, g.duo.timers)
	}
}

func TestDuoBystanderMarksClueGiverSideAndEndsTurn(t *testing.T) {
	g, _ := duoGame(t, 14)
	turn := g.turn
	duoClue(t, g)
	tile := duoTile(g, turn, cnNeutralCol, cnDuoAgent) // bystander here, agent for the partner
	duoGuess(t, g, tile)
	if !g.duo.by[turn][tile] || g.duo.by[1-turn][tile] || g.revealed[tile] {
		t.Fatalf("bystander marks wrong: by %v/%v revealed %v", g.duo.by[turn][tile], g.duo.by[1-turn][tile], g.revealed[tile])
	}
	if g.phase != cnClue || g.turn != 1-turn || g.duo.timers != cnDuoTimers-1 {
		t.Fatalf("bystander did not end the turn: phase %q turn %d timers %d", g.phase, g.turn, g.duo.timers)
	}
	// It is still an agent on the other side: the next clue can find it.
	duoClue(t, g)
	duoGuess(t, g, tile)
	if !g.revealed[tile] {
		t.Fatal("a tile marked bystander on one side could not be found from the other")
	}
}

func TestDuoAssassinLoses(t *testing.T) {
	g, fo := duoGame(t, 15)
	duoClue(t, g)
	tile := duoTile(g, g.turn, cnAssassin, "")
	duoGuess(t, g, tile)
	if g.phase != cnOver || g.duo.result != "lose" {
		t.Fatalf("assassin: phase %q result %q", g.phase, g.duo.result)
	}
	g.broadcastViews()
	v := cnLast(t, fo, 0)
	if len(v.PartnerKey) != cnTiles || v.Shown[tile] != cnAssassin {
		t.Fatalf("game-over view: partnerKey %d, shown %q", len(v.PartnerKey), v.Shown[tile])
	}
}

func TestDuoFindingAllFifteenWins(t *testing.T) {
	g, _ := duoGame(t, 16)
	for g.phase != cnOver {
		if g.phase != cnClue {
			t.Fatalf("unexpected phase %q", g.phase)
		}
		turn := g.turn
		duoClue(t, g)
		for g.phase == cnGuess && g.turn == turn {
			duoGuess(t, g, duoTile(g, turn, cnDuoAgent, ""))
		}
	}
	if g.duo.result != "win" || g.duoFound() != cnDuoAgents {
		t.Fatalf("result %q found %d", g.duo.result, g.duoFound())
	}
}

func TestDuoTimerRunsOutIntoSuddenDeath(t *testing.T) {
	g, _ := duoGame(t, 17)
	for i := 0; i < cnDuoTimers; i++ {
		duoClue(t, g)
		duoGuess(t, g, duoTile(g, g.turn, cnDuoAgent, ""))
		if g.phase == cnGuess {
			cnCmd(t, g, g.duoSeat(1-g.turn), false, map[string]any{"t": cnMsgPass})
		}
	}
	if g.phase != cnSudden || g.duo.timers != 0 {
		t.Fatalf("after %d turns: phase %q timers %d", cnDuoTimers, g.phase, g.duo.timers)
	}
	// No more clues in sudden death.
	cnCmd(t, g, 0, false, map[string]any{"t": cnMsgClue, "word": "x", "count": 1})
	if g.clue != nil {
		t.Fatal("a clue was accepted in sudden death")
	}
	// Seat 0 taps an agent on its partner's side: it counts.
	partner := 1 - g.players[0].team
	before := g.duoFound()
	cnCmd(t, g, 0, false, map[string]any{"t": cnMsgGuess, "tile": duoTile(g, partner, cnDuoAgent, "")})
	if g.duoFound() != before+1 || g.phase != cnSudden {
		t.Fatalf("sudden agent: found %d (was %d) phase %q", g.duoFound(), before, g.phase)
	}
	// Then a bystander on the partner's side loses.
	cnCmd(t, g, 0, false, map[string]any{"t": cnMsgGuess, "tile": duoTile(g, partner, cnNeutralCol, "")})
	if g.phase != cnOver || g.duo.result != "lose" {
		t.Fatalf("sudden bystander: phase %q result %q", g.phase, g.duo.result)
	}
}

func TestDuoRestartKeepsModeAndTeamsStillWork(t *testing.T) {
	g, _ := duoGame(t, 18)
	duoClue(t, g)
	duoGuess(t, g, duoTile(g, g.turn, cnAssassin, ""))
	cnCmd(t, g, 0, true, map[string]any{"t": cnMsgRestart})
	if g.phase != cnLobby || g.mode != cnModeDuo || g.duo.timers != 0 {
		t.Fatalf("restart: phase %q mode %q timers %d", g.phase, g.mode, g.duo.timers)
	}
	cnCmd(t, g, 0, true, map[string]any{"t": cnMsgMode, "mode": cnModeTeams})
	if g.mode != cnModeTeams {
		t.Fatal("could not switch back to teams")
	}
	// Two players cannot start the teams game (needs a spymaster + guesser per team).
	cnCmd(t, g, 0, true, map[string]any{"t": cnMsgStart})
	if g.phase != cnLobby {
		t.Fatalf("teams game started with two players: phase %q", g.phase)
	}
}
