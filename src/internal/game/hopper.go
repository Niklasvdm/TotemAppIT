package game

import (
	"encoding/json"
	"log/slog"
	"sort"
	"time"
)

// hopperGame is the Frogger-inspired race. Each player crosses their OWN board,
// and the boards are fully independent and deterministic (obstacles are a pure
// function of time, with no cross-player interaction), so the simulation runs
// entirely CLIENT-SIDE: hops, traffic, logs, collisions, the timer and lives all
// live in the browser and render at the display's refresh rate, with nothing in
// the network hot path. That removes the input lag the old 30Hz
// server-authoritative version had over the WAF.
//
// This server is therefore just a lobby plus a shared scoreboard: it starts the
// round (a generation counter the clients watch to (re)seed their local sim),
// relays each client's reported progress into a race table every seat sees, and
// decides when the race is over and who won. Event-driven (TickHz 0): it pushes
// only when something changes, like the turn games. The level set itself lives
// in the client (games/hopper/levels.ts).

const (
	hopMaxPlayers = 8
	hopStartLives = 3

	hopLobby = "lobby"
	hopPlay  = "play"
	hopOver  = "over"

	hopMsgProgress = "progress" // {lvl,h,score,lives,fin,dead} from a client's local sim
)

// hopPlayer is now just identity plus the latest progress the client reported.
type hopPlayer struct {
	name string
	meta string

	level int
	homes int // home slots filled on the current level
	score int
	lives int
	fin   bool
	dead  bool
	wins  int
}

type hopperGame struct {
	out     Outbox
	players map[int]*hopPlayer
	phase   string
	gen     int // round generation; bumped on each start so clients reseed their sim
	winner  int
	gone    map[int]bool // seats whose socket dropped but seat held
}

func newHopperGame(out Outbox, _ uint64) Game {
	return &hopperGame{
		out:     out,
		players: map[int]*hopPlayer{},
		phase:   hopLobby,
		winner:  -1,
		gone:    map[int]bool{},
	}
}

// --- Game interface ---------------------------------------------------------

func (g *hopperGame) AddPlayer(name, meta string) (int, bool) {
	seat := -1
	for s := 0; s < hopMaxPlayers; s++ {
		if _, taken := g.players[s]; !taken {
			seat = s
			break
		}
	}
	if seat == -1 {
		return 0, false
	}
	g.players[seat] = &hopPlayer{name: name, meta: meta, lives: hopStartLives}
	delete(g.gone, seat)
	return seat, true
}

func (g *hopperGame) RemovePlayer(seat int) {
	delete(g.players, seat)
	delete(g.gone, seat)
	if g.phase == hopPlay {
		g.checkOver()
	}
	g.broadcast()
}

func (g *hopperGame) Roster() []RosterEntry {
	out := make([]RosterEntry, 0, len(g.players))
	for s, p := range g.players {
		out = append(out, RosterEntry{S: s, N: p.name, M: p.meta, W: p.wins, Gone: g.gone[s]})
	}
	return out
}

func (g *hopperGame) WelcomeExtra() WelcomeExtra { return WelcomeExtra{} }
func (g *hopperGame) Joined(seat int)            { g.out.Send(seat, g.snapshot()) }
func (g *hopperGame) Dropped(seat int) {
	g.gone[seat] = true
	if g.phase == hopPlay {
		g.checkOver()
	}
	g.broadcast()
}
func (g *hopperGame) ToLobby() { g.resetToLobby(); g.broadcast() }

// Event-driven: no clock. The clients drive their own sims; the server only
// reacts to start/progress/restart frames.
func (g *hopperGame) TickHz() int    { return 0 }
func (g *hopperGame) Tick(time.Time) {}

func (g *hopperGame) Command(seat int, isHost bool, raw []byte) {
	var msg struct {
		T     string `json:"t"`
		Level int    `json:"lvl"`
		Homes int    `json:"h"`
		Score int    `json:"score"`
		Lives int    `json:"lives"`
		Fin   bool   `json:"fin"`
		Dead  bool   `json:"dead"`
	}
	if json.Unmarshal(raw, &msg) != nil {
		return
	}
	p := g.players[seat]
	if p == nil {
		return
	}
	switch msg.T {
	case hopMsgProgress:
		if g.phase != hopPlay {
			return
		}
		p.level, p.homes, p.score, p.lives = msg.Level, msg.Homes, msg.Score, msg.Lives
		if msg.Fin && !p.fin {
			p.fin = true
			p.wins++ // "finished all levels" is a win for the roster tally
		}
		if msg.Dead {
			p.dead = true
		}
		g.checkOver()
		g.broadcast()
	case MsgStart, MsgRestart:
		if !isHost {
			return
		}
		if g.phase == hopPlay {
			// The host can click "Play again" while the round still looks live to the
			// server: their own finish/death progress has arrived (the socket is
			// ordered, so it precedes the click), but a lagging opponent has not yet
			// reported done. Only a Restart is honoured mid-round, and only when no
			// OTHER seat is still hopping, so one player's replay cannot abort a race
			// another seat is still running. A lobby Start never legitimately arrives
			// mid-round, so it is ignored. This branch mutates nothing; start() below
			// resets every seat.
			if msg.T != MsgRestart {
				return
			}
			for s2, p2 := range g.players {
				if s2 != seat && !p2.fin && !p2.dead && !g.gone[s2] {
					return // someone else is still hopping; leave the round alone
				}
			}
		}
		slog.Debug("hopper start", "event", "cmd", "game", "hopper", "seat", seat, "cmd", msg.T)
		g.start()
		g.out.BroadcastRoster()
		g.broadcast()
	}
}

// --- lifecycle --------------------------------------------------------------

func (g *hopperGame) start() {
	g.phase = hopPlay
	g.gen++
	g.winner = -1
	for _, p := range g.players {
		p.level, p.homes, p.score = 0, 0, 0
		p.lives = hopStartLives
		p.fin, p.dead = false, false
	}
}

func (g *hopperGame) resetToLobby() {
	g.phase = hopLobby
	g.winner = -1
	for _, p := range g.players {
		p.fin, p.dead = false, false
	}
}

// checkOver ends the race once every present player has finished or died. A seat
// whose socket has dropped (gone) no longer blocks the finish.
func (g *hopperGame) checkOver() {
	if g.phase != hopPlay || len(g.players) == 0 {
		return
	}
	for s, p := range g.players {
		if !p.fin && !p.dead && !g.gone[s] {
			return
		}
	}
	g.phase = hopOver
	g.winner = g.leader()
}

// leader is the highest score, ties broken by the lowest seat.
func (g *hopperGame) leader() int {
	best, bestScore := -1, -1
	seats := make([]int, 0, len(g.players))
	for s := range g.players {
		seats = append(seats, s)
	}
	sort.Ints(seats)
	for _, s := range seats {
		if p := g.players[s]; p.score > bestScore {
			best, bestScore = s, p.score
		}
	}
	return best
}

// --- snapshot + broadcast ---------------------------------------------------

type hopRaceDTO struct {
	S     int    `json:"s"`
	N     string `json:"n"`
	Level int    `json:"lvl"`
	Homes int    `json:"h"`
	Score int    `json:"score"`
	Lives int    `json:"lives"`
	Fin   bool   `json:"fin"`
	Dead  bool   `json:"dead"`
}

type hopSnapshot struct {
	T      string       `json:"t"`
	Ph     string       `json:"ph"`
	Gen    int          `json:"gen"`
	Winner int          `json:"win"`
	Race   []hopRaceDTO `json:"race"`
}

func (g *hopperGame) snapshot() hopSnapshot {
	s := hopSnapshot{T: MsgState, Ph: g.phase, Gen: g.gen, Winner: g.winner}
	seats := make([]int, 0, len(g.players))
	for st := range g.players {
		seats = append(seats, st)
	}
	sort.Ints(seats)
	for _, st := range seats {
		p := g.players[st]
		s.Race = append(s.Race, hopRaceDTO{
			S: st, N: p.name, Level: p.level, Homes: p.homes, Score: p.score,
			Lives: p.lives, Fin: p.fin, Dead: p.dead,
		})
	}
	if s.Race == nil {
		s.Race = []hopRaceDTO{}
	}
	return s
}

func (g *hopperGame) broadcast() {
	snap := g.snapshot()
	for _, seat := range g.out.Seats() {
		g.out.Send(seat, snap)
	}
}
