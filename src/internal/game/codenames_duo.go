package game

// Codenames Duo: the two-player co-op variant, run by the same codenamesGame
// when the host switches the lobby to mode "duo".
//
// Each player sits on one side of a double-sided key card and sees only their
// side. Per side: 9 agents, 3 assassins, 13 bystanders. The sides overlap so
// there are 15 distinct agents to find together. Turns alternate: one side gives a
// one-word clue for agents on THEIR side, the other side guesses. A guess is
// checked against the clue-giver's side:
//   - agent: it is found, keep guessing (Duo has no count+1 limit)
//   - bystander: the turn ends, and that tile is marked as a bystander for the
//     clue-giver's side (it can still be an agent on the other side)
//   - assassin: both players lose at once
// Every turn spends one timer token, however it ended. When the timer runs out
// with agents left, sudden death: no more clues, either player taps a word they
// think is an agent on their partner's side, and any miss loses.

const (
	cnDuoPlayers = 2
	cnDuoTimers  = 9  // standard game length in turns
	cnDuoAgents  = 15 // distinct agents across both sides
	cnDuoAgent   = "agent"
)

// cnDuoLayout is the double-sided key card as (side A, side B, how many tiles).
// It is the published Duo distribution: 3 shared agents, and each side's 9 agents
// and 3 assassins spread over the other side's colours.
var cnDuoLayout = []struct {
	a, b string
	n    int
}{
	{cnDuoAgent, cnDuoAgent, 3},
	{cnDuoAgent, cnNeutralCol, 5},
	{cnDuoAgent, cnAssassin, 1},
	{cnNeutralCol, cnDuoAgent, 5},
	{cnAssassin, cnDuoAgent, 1},
	{cnAssassin, cnAssassin, 1},
	{cnAssassin, cnNeutralCol, 1},
	{cnNeutralCol, cnAssassin, 1},
	{cnNeutralCol, cnNeutralCol, 7},
}

// duoState is the Duo half of the game. turn on codenamesGame is the side
// giving the current clue; revealed marks found agents (and the assassin hit).
type duoState struct {
	key      [2][]string // key[side][tile]: that side's colour
	by       [2][]bool   // by[side][tile]: revealed as a bystander from that side's key
	timers   int         // turns left before sudden death
	guessed  int         // agents found on the current clue
	result   string      // "", "win", "lose"
	assassin int         // the tile that lost the game, or -1
}

// canStartDuo needs exactly two players, one on each side.
func (g *codenamesGame) canStartDuo() bool {
	if len(g.players) != cnDuoPlayers {
		return false
	}
	var side [2]int
	for _, p := range g.players {
		side[p.team]++
	}
	return side[0] == 1 && side[1] == 1
}

// dealDuo lays out 25 words and a fresh double-sided key.
func (g *codenamesGame) dealDuo() {
	deck := append([]string(nil), codenamesWords...)
	g.rng.Shuffle(len(deck), func(i, j int) { deck[i], deck[j] = deck[j], deck[i] })
	g.words = deck[:cnTiles]

	pairs := make([][2]string, 0, cnTiles)
	for _, l := range cnDuoLayout {
		for i := 0; i < l.n; i++ {
			pairs = append(pairs, [2]string{l.a, l.b})
		}
	}
	g.rng.Shuffle(len(pairs), func(i, j int) { pairs[i], pairs[j] = pairs[j], pairs[i] })

	d := duoState{timers: cnDuoTimers, assassin: -1}
	for side := 0; side < 2; side++ {
		d.key[side] = make([]string, cnTiles)
		d.by[side] = make([]bool, cnTiles)
		for i, pr := range pairs {
			d.key[side][i] = pr[side]
		}
	}
	g.duo = d
	g.key = nil // the teams key; Duo keeps its own per side
	g.revealed = make([]bool, cnTiles)
	g.turn = g.rng.IntN(2) // which side gives the first clue
	g.clue = nil
	g.guesses = 0
	g.winner = -1
	g.tileVote = map[int]int{}
	g.phase = cnClue
}

// duoCommand applies a clue / guess / pass in Duo. confirm (the teams vote) is
// meaningless with one guesser and is ignored.
func (g *codenamesGame) duoCommand(p *cnPlayer, t, rawWord string, count, tile int) {
	switch t {
	case cnMsgClue:
		if g.phase != cnClue || p.team != g.turn {
			return
		}
		word, ok := cnValidClue(rawWord, count)
		if !ok {
			return
		}
		g.clue = &cnClueInfo{Word: word, Count: count}
		g.duo.guessed = 0
		g.phase = cnGuess

	case cnMsgGuess:
		switch g.phase {
		case cnGuess:
			// Only the guesser taps, and the tile is judged on the clue-giver's side.
			if p.team == g.turn || !g.duoGuessable(tile, g.turn) {
				return
			}
			g.duoReveal(tile, g.turn)
		case cnSudden:
			// Sudden death: you tap what you think is an agent on your PARTNER's side.
			if !g.duoGuessable(tile, 1-p.team) {
				return
			}
			g.duoSuddenReveal(tile, 1-p.team)
		}

	case cnMsgPass:
		// The guesser must find at least one agent before stopping.
		if g.phase != cnGuess || p.team == g.turn || g.duo.guessed == 0 {
			return
		}
		g.duoEndTurn()
	}
}

// duoGuessable: on the board, not found yet, and not already shown to be a
// bystander on the side it would be judged against.
func (g *codenamesGame) duoGuessable(tile, side int) bool {
	return tile >= 0 && tile < cnTiles && !g.revealed[tile] && !g.duo.by[side][tile]
}

// duoReveal resolves a normal-turn guess against side's key.
func (g *codenamesGame) duoReveal(tile, side int) {
	switch g.duo.key[side][tile] {
	case cnDuoAgent:
		g.revealed[tile] = true
		g.duo.guessed++
		if g.duoFound() == cnDuoAgents {
			g.duoEnd("win")
			return
		}
		// Nothing left on the clue-giver's side: the turn cannot go on.
		if g.duoLeft(side) == 0 {
			g.duoEndTurn()
		}
	case cnAssassin:
		g.revealed[tile] = true
		g.duo.assassin = tile
		g.duoEnd("lose")
	default: // bystander
		g.duo.by[side][tile] = true
		g.duoEndTurn()
	}
}

// duoSuddenReveal resolves a sudden-death guess: an agent counts, anything else
// loses.
func (g *codenamesGame) duoSuddenReveal(tile, side int) {
	switch g.duo.key[side][tile] {
	case cnDuoAgent:
		g.revealed[tile] = true
		if g.duoFound() == cnDuoAgents {
			g.duoEnd("win")
		}
	case cnAssassin:
		g.revealed[tile] = true
		g.duo.assassin = tile
		g.duoEnd("lose")
	default:
		g.duo.by[side][tile] = true
		g.duoEnd("lose")
	}
}

// duoEndTurn spends a timer token and hands the clue to the other side, unless
// that side has no agents left to clue (then the same side clues again). With
// the timer gone, the game goes to sudden death.
func (g *codenamesGame) duoEndTurn() {
	g.duo.timers--
	g.clue = nil
	g.duo.guessed = 0
	if g.duo.timers <= 0 {
		g.phase = cnSudden
		return
	}
	next := 1 - g.turn
	if g.duoLeft(next) == 0 {
		next = g.turn
	}
	g.turn = next
	g.phase = cnClue
}

func (g *codenamesGame) duoEnd(result string) {
	g.duo.result = result
	g.clue = nil
	g.phase = cnOver
}

// duoFound counts found agents (revealed tiles other than a hit assassin).
func (g *codenamesGame) duoFound() int {
	n := 0
	for i, r := range g.revealed {
		if r && i != g.duo.assassin {
			n++
		}
	}
	return n
}

// duoLeft counts the agents on side's key that are still hidden.
func (g *codenamesGame) duoLeft(side int) int {
	n := 0
	for i, k := range g.duo.key[side] {
		if k == cnDuoAgent && !g.revealed[i] {
			n++
		}
	}
	return n
}

// duoView fills the Duo part of a seat's view. Each seat gets only its own side
// of the key until the game is over.
func (g *codenamesGame) duoView(v *cnView, me *cnPlayer) {
	if len(g.duo.key[0]) != cnTiles {
		return // lobby: nothing dealt yet
	}
	v.DuoBy = [][]bool{g.duo.by[0], g.duo.by[1]}
	v.Timers = g.duo.timers
	v.Found = g.duoFound()
	v.DuoGuessed = g.duo.guessed
	v.DuoResult = g.duo.result
	v.Shown = make([]string, cnTiles)
	for i, r := range g.revealed {
		switch {
		case r && i == g.duo.assassin:
			v.Shown[i] = cnAssassin
		case r:
			v.Shown[i] = cnDuoAgent
		}
	}
	if me == nil {
		return
	}
	v.Key = g.duo.key[me.team]
	v.DuoMine = g.duoLeft(me.team)
	if g.phase == cnOver {
		v.PartnerKey = g.duo.key[1-me.team]
	}
}
