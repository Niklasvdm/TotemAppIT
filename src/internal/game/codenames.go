package game

import (
	"encoding/json"
	"log/slog"
	"math/rand/v2"
	"sort"
	"strings"
	"time"
)

// codenamesGame is Codenames as a Game: two teams, a hidden colour key only the
// spymasters see, a 5x5 word grid, clue -> guess turns, and an assassin that ends
// the game. It is event-driven (TickHz 0): the room pushes only when a command
// changes something. Rules follow the base game (see docs/games-architecture.md).
//
// The whole point of this game for the engine is the per-seat PRIVATE view:
// spymasters receive the full key, guessers never do. That is done by rendering a
// different view per seat and pushing each seat its own through Outbox.Send.
//
// The room also runs Codenames Duo, the two-player co-op variant, picked by the
// host in the lobby (mode "duo"). Its rules live in codenames_duo.go; this file
// only routes the shared commands to them.

const (
	cnTiles       = 25 // 5x5 board
	cnStartAgents = 9  // the team that goes first gets the extra agent
	cnOtherAgents = 8
	cnNeutrals    = 7
	// 9 + 8 + 7 + 1 assassin = 25.
	cnMaxPlayers = 10
)

// tile colours (also the win/loss discriminators).
const (
	cnRedCol     = "red"
	cnBlueCol    = "blue"
	cnNeutralCol = "neutral"
	cnAssassin   = "assassin"
)

// phases.
const (
	cnLobby  = "lobby"
	cnClue   = "clue"   // waiting for the current team's spymaster
	cnGuess  = "guess"  // waiting for the current team's guessers
	cnSudden = "sudden" // Duo only: the timer ran out, any miss loses
	cnOver   = "over"
)

// lobby modes.
const (
	cnModeTeams = "teams" // the base game: two teams, spymasters, 4+ players
	cnModeDuo   = "duo"   // Codenames Duo: two players, co-op (codenames_duo.go)
)

// client message types.
const (
	cnMsgSetup   = "setup"   // choose team + role in the lobby
	cnMsgStart   = "start"   // host deals a board and begins
	cnMsgClue    = "clue"    // spymaster: word + count
	cnMsgGuess   = "guess"   // guesser: vote/OK a tile (toggle)
	cnMsgPass    = "pass"    // guesser: vote to end the turn (toggle)
	cnMsgConfirm = "confirm" // guesser: finalize once the team vote has a majority
	cnMsgRestart = "restart" // host: back to the lobby for a new game
	cnMsgMode    = "mode"    // host: switch the lobby between teams and duo
)

// cnPassVote is the sentinel "tile" a guesser votes to end the turn.
const cnPassVote = -1

type cnPlayer struct {
	name      string
	avatar    string // optional totem slug, from join meta
	team      int    // 0 = red, 1 = blue
	spymaster bool
}

type cnClueInfo struct {
	Word  string `json:"word"`
	Count int    `json:"count"`
}

type codenamesGame struct {
	out Outbox
	rng *rand.Rand

	players map[int]*cnPlayer

	mode     string // cnModeTeams or cnModeDuo; survives a restart
	phase    string
	words    []string // 25 words
	key      []string // 25 colours (the secret)
	revealed []bool   // 25

	turn    int // current team (0 red, 1 blue)
	clue    *cnClueInfo
	guesses int // guesses remaining this clue
	winner  int // -1 none, else team

	// Team vote: each active-team guesser votes a tile (or cnPassVote). A tile
	// flips / the turn ends only on an explicit confirm once a value has a
	// majority of the guessers. Cleared whenever the board state moves on.
	tileVote map[int]int // seat -> tile (or cnPassVote)

	duo duoState // Codenames Duo state, unused in teams mode
}

func newCodenamesGame(out Outbox, seed uint64) Game {
	return &codenamesGame{
		out:      out,
		rng:      rand.New(rand.NewPCG(seed, 0x243f6a8885a308d3)),
		players:  map[int]*cnPlayer{},
		mode:     cnModeTeams,
		phase:    cnLobby,
		winner:   -1,
		tileVote: map[int]int{},
	}
}

// --- Game interface ---------------------------------------------------------

func (g *codenamesGame) AddPlayer(name, meta string) (int, bool) {
	// Lowest free seat, balancing the new player onto the smaller team.
	seat := -1
	for s := 0; s < cnMaxPlayers; s++ {
		if _, taken := g.players[s]; !taken {
			seat = s
			break
		}
	}
	if seat == -1 || (g.mode == cnModeDuo && len(g.players) >= cnDuoPlayers) {
		return 0, false // Duo is strictly two players
	}
	g.players[seat] = &cnPlayer{name: name, avatar: meta, team: g.smallerTeam()}
	return seat, true
}

func (g *codenamesGame) RemovePlayer(seat int) {
	delete(g.players, seat)
	g.broadcastViews()
}

func (g *codenamesGame) Roster() []RosterEntry {
	out := make([]RosterEntry, 0, len(g.players))
	for s, p := range g.players {
		out = append(out, RosterEntry{S: s, N: p.name, M: p.avatar})
	}
	return out
}

func (g *codenamesGame) WelcomeExtra() WelcomeExtra { return WelcomeExtra{} }

// Joined refreshes EVERY connected seat, not just the new one: a turn-based game
// has no tick, so a join/drop is the only moment existing players' lobby views
// get updated.
func (g *codenamesGame) Joined(int) { g.broadcastViews() }

func (g *codenamesGame) Dropped(int) { g.broadcastViews() } // others see "gone"

func (g *codenamesGame) ToLobby() { g.resetToLobby(); g.broadcastViews() }

func (g *codenamesGame) TickHz() int      { return 0 } // event-driven
func (g *codenamesGame) Tick(_ time.Time) {}

func (g *codenamesGame) Command(seat int, isHost bool, raw []byte) {
	var c struct {
		T         string `json:"t"`
		Team      int    `json:"team"`
		Spymaster bool   `json:"spymaster"`
		Word      string `json:"word"`
		Count     int    `json:"count"`
		Tile      int    `json:"tile"`
		Mode      string `json:"mode"`
	}
	if json.Unmarshal(raw, &c) != nil {
		return
	}
	p := g.players[seat]
	if p == nil {
		return
	}
	slog.Debug("codenames command", "event", "cmd", "game", "codenames", "seat", seat, "cmd", c.T)

	switch c.T {
	case cnMsgMode:
		if !isHost || g.phase != cnLobby || !g.setMode(c.Mode) {
			return
		}

	case cnMsgSetup:
		if g.phase != cnLobby {
			return
		}
		if g.mode == cnModeDuo {
			// Duo has no roles: just pick a side, and only an empty one.
			if (c.Team == 0 || c.Team == 1) && g.sideFree(c.Team, seat) {
				p.team = c.Team
			}
			break
		}
		team := p.team
		if c.Team == 0 || c.Team == 1 {
			team = c.Team
		}
		spymaster := c.Spymaster
		if spymaster {
			// One spymaster per team: the first to claim it keeps the role.
			for s, q := range g.players {
				if s != seat && q.team == team && q.spymaster {
					spymaster = false
					break
				}
			}
		}
		p.team, p.spymaster = team, spymaster

	case cnMsgStart:
		if !isHost || g.phase != cnLobby {
			return
		}
		if g.mode == cnModeDuo {
			if !g.canStartDuo() {
				return
			}
			g.dealDuo()
			break
		}
		if !g.canStart() {
			return
		}
		g.deal()

	case cnMsgClue, cnMsgGuess, cnMsgPass, cnMsgConfirm:
		if g.mode == cnModeDuo {
			g.duoCommand(p, c.T, c.Word, c.Count, c.Tile)
			break
		}
		g.teamsCommand(seat, p, c.T, c.Word, c.Count, c.Tile)

	case cnMsgRestart:
		if !isHost || g.phase != cnOver {
			return
		}
		g.resetToLobby()

	default:
		return
	}
	g.broadcastViews()
}

// teamsCommand applies a clue / guess / pass / confirm in the base (teams) game.
func (g *codenamesGame) teamsCommand(seat int, p *cnPlayer, t, rawWord string, count, tile int) {
	switch t {
	case cnMsgClue:
		if g.phase != cnClue || p.team != g.turn || !p.spymaster {
			return
		}
		word, ok := cnValidClue(rawWord, count)
		if !ok {
			return
		}
		g.clue = &cnClueInfo{Word: word, Count: count}
		if count == 0 {
			g.guesses = g.unrevealed() // 0 means "unlimited" in the base rules
		} else {
			g.guesses = count + 1 // the team may guess the number, plus one
		}
		g.phase = cnGuess

	case cnMsgGuess:
		// A guesser votes for (or OKs another player's) tile; it flips only on an
		// explicit confirm once a tile has a majority. Clicking the same tile
		// again toggles the vote off.
		if g.phase != cnGuess || p.team != g.turn || p.spymaster {
			return
		}
		if tile < 0 || tile >= cnTiles || g.revealed[tile] {
			return
		}
		if cur, ok := g.tileVote[seat]; ok && cur == tile {
			delete(g.tileVote, seat) // re-clicking the same tile toggles the vote off
		} else {
			g.tileVote[seat] = tile
		}

	case cnMsgPass:
		if g.phase != cnGuess || p.team != g.turn || p.spymaster {
			return
		}
		if cur, ok := g.tileVote[seat]; ok && cur == cnPassVote {
			delete(g.tileVote, seat)
		} else {
			g.tileVote[seat] = cnPassVote
		}

	case cnMsgConfirm:
		if g.phase != cnGuess || p.team != g.turn || p.spymaster {
			return
		}
		target, ok := g.voteMajority()
		if !ok {
			return
		}
		g.tileVote = map[int]int{} // consumed; reveal/endTurn may clear again
		if target == cnPassVote {
			g.endTurn()
		} else {
			g.reveal(target)
		}
	}
}

// cnValidClue trims a clue and checks the shared rule for both modes: a single
// word (no whitespace) and a count of 0..9.
func cnValidClue(raw string, count int) (string, bool) {
	word := strings.TrimSpace(raw)
	if word == "" || strings.ContainsAny(word, " \t\n") || count < 0 || count > 9 {
		return "", false
	}
	return word, true
}

// setMode switches the lobby between teams and duo. Duo needs at most two seated
// players; switching to it drops the spymaster roles and puts the two players on
// opposite sides.
func (g *codenamesGame) setMode(mode string) bool {
	switch mode {
	case cnModeTeams:
	case cnModeDuo:
		if len(g.players) > cnDuoPlayers {
			return false
		}
		side := map[int]bool{}
		for _, s := range sortedSeats(g.players) {
			q := g.players[s]
			q.spymaster = false
			if side[q.team] {
				q.team = 1 - q.team
			}
			side[q.team] = true
		}
	default:
		return false
	}
	g.mode = mode
	return true
}

// sideFree reports whether no player other than seat sits on the given side.
func (g *codenamesGame) sideFree(team, seat int) bool {
	for s, q := range g.players {
		if s != seat && q.team == team {
			return false
		}
	}
	return true
}

// sortedSeats lists the seated players' seats in ascending order, so anything
// that walks the roster to make a choice does it deterministically.
func sortedSeats(m map[int]*cnPlayer) []int {
	out := make([]int, 0, len(m))
	for s := range m {
		out = append(out, s)
	}
	sort.Ints(out)
	return out
}

// --- rules ------------------------------------------------------------------

// deal lays out 25 random words and a fresh key: the starting team gets 9 agents,
// the other 8, plus 7 bystanders and 1 assassin, shuffled across the grid.
func (g *codenamesGame) deal() {
	deck := append([]string(nil), codenamesWords...)
	g.rng.Shuffle(len(deck), func(i, j int) { deck[i], deck[j] = deck[j], deck[i] })
	g.words = deck[:cnTiles]

	start := g.rng.IntN(2) // which team goes first (and gets the 9th agent)
	key := make([]string, 0, cnTiles)
	for i := 0; i < cnStartAgents; i++ {
		key = append(key, teamColour(start))
	}
	for i := 0; i < cnOtherAgents; i++ {
		key = append(key, teamColour(1-start))
	}
	for i := 0; i < cnNeutrals; i++ {
		key = append(key, cnNeutralCol)
	}
	key = append(key, cnAssassin)
	g.rng.Shuffle(len(key), func(i, j int) { key[i], key[j] = key[j], key[i] })

	g.key = key
	g.revealed = make([]bool, cnTiles)
	g.turn = start
	g.clue = nil
	g.guesses = 0
	g.winner = -1
	g.tileVote = map[int]int{}
	g.phase = cnClue
}

// reveal flips a tile for the current team and resolves the outcome.
func (g *codenamesGame) reveal(tile int) {
	g.revealed[tile] = true
	col := g.key[tile]
	switch col {
	case cnAssassin:
		g.win(1 - g.turn) // touching the assassin loses it for the current team
	case teamColour(g.turn):
		if g.agentsLeft(g.turn) == 0 {
			g.win(g.turn)
			return
		}
		g.guesses--
		if g.guesses <= 0 {
			g.endTurn()
		}
	case teamColour(1 - g.turn):
		// A guess onto the other team's agent helps them — and can win it for them.
		if g.agentsLeft(1-g.turn) == 0 {
			g.win(1 - g.turn)
			return
		}
		g.endTurn()
	default: // neutral bystander
		g.endTurn()
	}
}

func (g *codenamesGame) endTurn() {
	g.turn = 1 - g.turn
	g.clue = nil
	g.guesses = 0
	g.tileVote = map[int]int{}
	g.phase = cnClue
}

// guesserCount is how many non-spymasters are on the active (guessing) team.
func (g *codenamesGame) guesserCount() int {
	n := 0
	for _, p := range g.players {
		if p.team == g.turn && !p.spymaster {
			n++
		}
	}
	return n
}

// voteMajority returns the tile (or cnPassVote) with a strict majority of the
// guessers' votes, if one has it yet.
func (g *codenamesGame) voteMajority() (int, bool) {
	counts := map[int]int{}
	for _, tile := range g.tileVote {
		counts[tile]++
	}
	need := majority(g.guesserCount())
	for tile, n := range counts {
		if n >= need {
			return tile, true
		}
	}
	return 0, false
}

func (g *codenamesGame) win(team int) {
	g.winner = team
	g.phase = cnOver
}

func (g *codenamesGame) resetToLobby() {
	g.phase = cnLobby
	g.words = nil
	g.key = nil
	g.revealed = nil
	g.clue = nil
	g.guesses = 0
	g.turn = 0
	g.winner = -1
	g.tileVote = map[int]int{}
	g.duo = duoState{}
}

// agentsLeft counts a team's unrevealed agents.
func (g *codenamesGame) agentsLeft(team int) int {
	n := 0
	col := teamColour(team)
	for i, k := range g.key {
		if k == col && !g.revealed[i] {
			n++
		}
	}
	return n
}

func (g *codenamesGame) unrevealed() int {
	n := 0
	for _, r := range g.revealed {
		if !r {
			n++
		}
	}
	return n
}

// canStart requires both teams to field a spymaster and at least one guesser.
func (g *codenamesGame) canStart() bool {
	var spy, guess [2]int
	for _, p := range g.players {
		if p.spymaster {
			spy[p.team]++
		} else {
			guess[p.team]++
		}
	}
	return spy[0] > 0 && spy[1] > 0 && guess[0] > 0 && guess[1] > 0
}

func (g *codenamesGame) smallerTeam() int {
	var n [2]int
	for _, p := range g.players {
		n[p.team]++
	}
	if n[1] < n[0] {
		return 1
	}
	return 0
}

// --- per-seat views ---------------------------------------------------------

type cnRosterEntry struct {
	S         int    `json:"s"`
	N         string `json:"n"`
	Team      int    `json:"team"`
	Spymaster bool   `json:"spymaster"`
	Gone      bool   `json:"gone,omitempty"`
}

type cnView struct {
	T        string   `json:"t"`    // always "state"
	Mode     string   `json:"mode"` // "teams" or "duo"
	Phase    string   `json:"ph"`
	Words    []string `json:"words"`
	Revealed []bool   `json:"rev"`
	// Colours of REVEALED tiles, visible to everyone ("" while hidden).
	Shown []string `json:"shown"`
	// Key is the full 25-colour key, sent ONLY to spymasters (nil for guessers).
	// In Duo it is the seat's own side of the key card ("agent" / "neutral" /
	// "assassin"), and each player only ever receives their own side.
	Key []string `json:"key"`

	Turn     int         `json:"turn"`
	Clue     *cnClueInfo `json:"clue"`
	Guesses  int         `json:"guesses"`
	RedLeft  int         `json:"redLeft"`
	BlueLeft int         `json:"blueLeft"`
	Winner   int         `json:"winner"`

	You    cnRosterEntry   `json:"you"`
	Roster []cnRosterEntry `json:"roster"`

	// Team vote (guess phase): each guesser's vote, whether a majority is in, and
	// which tile it points at (cnPassVote = pass, -2 = no majority yet).
	Votes     []cnVoteDTO `json:"votes"`
	VoteReady bool        `json:"voteReady"`
	VoteTile  int         `json:"voteTile"`

	// Duo only (zero in teams mode). DuoBy[side][tile] marks a bystander that
	// side's key revealed (public, like the tokens on the table). PartnerKey is
	// the other side's key, sent only once the game is over.
	DuoBy      [][]bool `json:"duoBy"`
	Timers     int      `json:"timers"`
	Found      int      `json:"found"`
	DuoMine    int      `json:"duoMine"` // agents still hidden on YOUR side
	DuoGuessed int      `json:"duoGuessed"`
	DuoResult  string   `json:"duoResult"` // "", "win", "lose"
	PartnerKey []string `json:"partnerKey"`
}

type cnVoteDTO struct {
	S    int `json:"s"`
	Tile int `json:"tile"`
}

func (g *codenamesGame) viewFor(seat int) cnView {
	v := cnView{
		T: MsgState, Mode: g.mode, Phase: g.phase, Words: g.words, Revealed: g.revealed,
		Turn: g.turn, Clue: g.clue, Guesses: g.guesses, Winner: g.winner,
	}
	// A nil slice marshals to JSON null, and the client does .length/.map on these
	// (they are nil in the lobby, before the board is dealt). Keep them empty arrays.
	if v.Words == nil {
		v.Words = []string{}
	}
	if v.Revealed == nil {
		v.Revealed = []bool{}
	}
	if len(g.key) == cnTiles {
		v.RedLeft, v.BlueLeft = g.agentsLeft(0), g.agentsLeft(1)
		v.Shown = make([]string, cnTiles)
		for i := range g.key {
			if g.revealed[i] {
				v.Shown[i] = g.key[i]
			}
		}
	}

	me := g.players[seat]
	if me != nil {
		v.You = cnRosterEntry{S: seat, N: me.name, Team: me.team, Spymaster: me.spymaster}
		// The private view: only a spymaster sees the key.
		if me.spymaster && len(g.key) == cnTiles {
			v.Key = g.key
		}
	}

	connected := map[int]bool{}
	for _, s := range g.out.Seats() {
		connected[s] = true
	}
	// Ascending by seat so the board's player list is stable: ranging the map here
	// re-randomised the order on every state broadcast (each guess/vote triggers one),
	// which is why players saw their names "switch place" mid-game.
	for _, s := range sortedSeats(g.players) {
		p := g.players[s]
		v.Roster = append(v.Roster, cnRosterEntry{
			S: s, N: p.name, Team: p.team, Spymaster: p.spymaster, Gone: !connected[s],
		})
	}
	v.Votes = []cnVoteDTO{}
	for s, tile := range g.tileVote {
		v.Votes = append(v.Votes, cnVoteDTO{S: s, Tile: tile})
	}
	sort.Slice(v.Votes, func(i, j int) bool { return v.Votes[i].S < v.Votes[j].S })
	if target, ok := g.voteMajority(); ok {
		v.VoteReady, v.VoteTile = true, target
	} else {
		v.VoteTile = -2
	}
	v.DuoBy = [][]bool{}
	if g.mode == cnModeDuo {
		g.duoView(&v, me)
	}
	return v
}

// broadcastViews pushes every connected seat its own view (spymasters with the
// key, guessers without).
func (g *codenamesGame) broadcastViews() {
	for _, seat := range g.out.Seats() {
		g.out.Send(seat, g.viewFor(seat))
	}
}

// teamColour maps a team index to its agent colour.
func teamColour(team int) string {
	if team == 1 {
		return cnBlueCol
	}
	return cnRedCol
}
