package game

import (
	"encoding/json"
	"log/slog"
	"sort"
	"time"
)

// hopperGame is the Frogger-inspired realtime game (see hopper_levels.go for the
// board model). Unlike Bomberman it does NOT broadcast one shared arena: each
// player crosses their own board and may be on a different level, so every seat
// gets its own per-tick snapshot (Outbox.Send). Obstacles are not streamed; the
// client recreates them from the level set (mirrored in the client) and the
// snapshot's tick, and the server stays authoritative for hops and collisions.

const (
	hopTickHz     = 30
	hopMaxPlayers = 8
	hopStartLives = 3
	hopRespawnTicks = hopTickHz / 2 // 0.5s between death and respawn

	hopLobby = "lobby"
	hopPlay  = "play"
	hopOver  = "over"

	// scoring
	hopFwdPoints   = 10  // per new furthest row reached this crossing
	hopHomePoints  = 50  // per home slot filled
	hopLevelBonus  = 200 // clearing every home slot on a level
)

type hopInput struct{ dx, dy int }

type hopPlayer struct {
	name string
	meta string

	level   int
	fx      float64 // column position (fractional while riding a log)
	row     int
	bestRow int // furthest row this crossing, for forward-progress scoring

	lives int
	score int
	wins  int

	homes     []bool // filled home slots on the current level
	homesDone int

	alive        bool
	respawnAt    uint64 // tick the respawn completes, when !alive
	levelEndAt   uint64 // tick this life's timer expires
	finished     bool   // cleared every level
	dead         bool   // out of lives

	inQ []hopInput // queued hops, one consumed per tick (no drops on fast taps)
}

const hopInputQueueMax = 5 // cap so a spammer can't build a long backlog

type hopperGame struct {
	out     Outbox
	players map[int]*hopPlayer
	phase   string
	tick    uint64 // play-relative tick; obstacle time is tick/hopTickHz seconds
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
func (g *hopperGame) Joined(seat int)            { g.out.Send(seat, g.snapshotFor(seat)) }
func (g *hopperGame) Dropped(seat int)           { g.gone[seat] = true; if p := g.players[seat]; p != nil { p.inQ = nil } }
func (g *hopperGame) ToLobby()                   { g.resetToLobby(); g.broadcast() }
func (g *hopperGame) TickHz() int                { return hopTickHz }

func (g *hopperGame) Command(seat int, isHost bool, raw []byte) {
	var msg ClientMsg
	if json.Unmarshal(raw, &msg) != nil {
		return
	}
	p := g.players[seat]
	if p == nil {
		return
	}
	switch msg.T {
	case MsgInput:
		if g.phase == hopPlay && p.alive && !p.finished && !p.dead {
			// a hop is edge-triggered on the client (one per keypress); queue it
			// and consume one per tick so fast taps are never dropped.
			in := hopInput{dx: clampHop(msg.DX), dy: clampHop(msg.DY)}
			if (in.dx != 0 || in.dy != 0) && len(p.inQ) < hopInputQueueMax {
				p.inQ = append(p.inQ, in)
			}
		}
	case MsgStart, MsgRestart:
		if !isHost {
			return
		}
		if g.phase == hopPlay {
			return
		}
		slog.Debug("hopper start", "event", "cmd", "game", "hopper", "seat", seat, "cmd", msg.T)
		g.start()
		g.out.BroadcastRoster()
		g.broadcast()
	}
}

func clampHop(v int) int {
	if v > 0 {
		return 1
	}
	if v < 0 {
		return -1
	}
	return 0
}

// --- lifecycle --------------------------------------------------------------

func (g *hopperGame) start() {
	g.phase = hopPlay
	g.tick = 0
	g.winner = -1
	for _, p := range g.players {
		p.level = 0
		p.lives = hopStartLives
		p.score = 0
		p.finished = false
		p.dead = false
		p.inQ = nil
		g.enterLevel(p, 0)
	}
}

func (g *hopperGame) resetToLobby() {
	g.phase = hopLobby
	g.winner = -1
	for _, p := range g.players {
		p.alive = false
		p.inQ = nil
	}
}

// enterLevel places the player at the start row of level idx and (re)arms the
// per-life timer.
func (g *hopperGame) enterLevel(p *hopPlayer, idx int) {
	p.level = idx
	lv := hopLevels[idx]
	p.homes = make([]bool, len(lv.HomeCols))
	p.homesDone = 0
	g.spawn(p)
}

// spawn drops the player on the start row, timer re-armed.
func (g *hopperGame) spawn(p *hopPlayer) {
	lv := hopLevels[p.level]
	p.row = 0
	p.fx = float64(lv.W / 2)
	p.bestRow = 0
	p.alive = true
	p.respawnAt = 0
	p.inQ = nil // a fresh frog ignores hops queued by the previous one
	p.levelEndAt = g.tick + uint64(lv.TimeSec)*hopTickHz
}

// --- Tick -------------------------------------------------------------------

func (g *hopperGame) Tick(_ time.Time) {
	if g.phase == hopLobby {
		// Slow keepalive so a dead socket is noticed, like Bomberman's lobby pulse.
		g.tick++
		if g.tick%hopTickHz == 0 {
			g.broadcast()
		}
		return
	}
	if g.phase == hopOver {
		return
	}
	g.tick++
	g.step()
	g.broadcast()
}

// --- snapshot + broadcast ---------------------------------------------------

type hopMeDTO struct {
	Level    int     `json:"lvl"`
	FX       float64 `json:"fx"`
	Row      int     `json:"row"`
	Alive    bool    `json:"alive"`
	Lives    int     `json:"lives"`
	Score    int     `json:"score"`
	Homes    []bool  `json:"homes"`
	Finished bool    `json:"fin"`
	Dead     bool    `json:"dead"`
	TimeLeft float64 `json:"tl"` // seconds left this life
}

type hopRaceDTO struct {
	S     int    `json:"s"`
	N     string `json:"n"`
	Level int    `json:"lvl"`
	Homes int    `json:"h"`
	Score int    `json:"score"`
	Fin   bool   `json:"fin"`
	Dead  bool   `json:"dead"`
}

type hopSnapshot struct {
	T      string       `json:"t"`
	K      uint64       `json:"k"` // obstacle-time tick
	Hz     int          `json:"hz"`
	Ph     string       `json:"ph"`
	Winner int          `json:"win"`
	Me     *hopMeDTO    `json:"me,omitempty"`
	Race   []hopRaceDTO `json:"race"`
}

func (g *hopperGame) snapshotFor(seat int) hopSnapshot {
	s := hopSnapshot{T: MsgState, K: g.tick, Hz: hopTickHz, Ph: g.phase, Winner: g.winner}
	if p := g.players[seat]; p != nil && g.phase != hopLobby {
		tl := 0.0
		if p.levelEndAt > g.tick {
			tl = float64(p.levelEndAt-g.tick) / hopTickHz
		}
		s.Me = &hopMeDTO{
			Level: p.level, FX: r2(p.fx), Row: p.row, Alive: p.alive, Lives: p.lives,
			Score: p.score, Homes: p.homes, Finished: p.finished, Dead: p.dead, TimeLeft: tl,
		}
	}
	// race line: every seat, ordered by seat
	seats := make([]int, 0, len(g.players))
	for st := range g.players {
		seats = append(seats, st)
	}
	sort.Ints(seats)
	for _, st := range seats {
		p := g.players[st]
		s.Race = append(s.Race, hopRaceDTO{S: st, N: p.name, Level: p.level, Homes: p.homesDone, Score: p.score, Fin: p.finished, Dead: p.dead})
	}
	if s.Race == nil {
		s.Race = []hopRaceDTO{}
	}
	return s
}

func (g *hopperGame) broadcast() {
	for _, seat := range g.out.Seats() {
		g.out.Send(seat, g.snapshotFor(seat))
	}
}
