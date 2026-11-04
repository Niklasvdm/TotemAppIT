package game

import (
	"encoding/json"
	"log/slog"
	"math/rand/v2"
	"sort"
	"time"
)

// shitheadGame is the card game Shithead (a.k.a. Karma/Palace): each player has
// three hidden face-down cards, three face-up cards on top of them, and a hand.
// You play up equal-or-higher than the pile, drawing back to three while the deck
// lasts; the last player still holding cards is the "shithead". Suit is irrelevant,
// so a card is just its rank (2..14, J=11 Q=12 K=13 A=14), which makes the
// multi-deck scaling trivial. This build uses the house rules requested:
//
//   2  — reset: the pile accepts anything next.
//   7  — the next player must play EQUAL OR LOWER than the card beneath the 7
//        (a 7 on a 5 → next plays <=5, or a 7, or a magic card). On an otherwise
//        empty base it means <=7.
//   8  — reverse the turn direction.
//   10 — burn the pile (it is removed from play); the same player goes again.
//   J  — copies the card directly beneath it (a J on a 7 behaves as a 7; a J
//        counts as that rank for four-of-a-kind).
//   four of a rank in a row on top (jacks counting as copies) — burns the pile.
//   four 10s played in a SINGLE move (no jacks) — instant win of the whole game.
//   if you cannot (or choose not to) play, you pick up the whole pile.
//
// Event-driven (TickHz 0), per-seat private views (your hand and your face-down
// count are yours; face-up cards are public).

const (
	shMaxPlayers = 15
	shRankJack   = 11
	shRankReset  = 2
	shRankSeven  = 7
	shRankEight  = 8
	shRankBurn   = 10
)

const (
	shLobby = "lobby"
	shPlay  = "play"
	shOver  = "over"
)

const (
	shMsgStart   = "start"
	shMsgPlay    = "play"    // {cards:[rank,...]} same-rank from hand/face-up
	shMsgFlip    = "flip"    // {slot} reveal a face-down card (blind), last resort
	shMsgPickup  = "pickup"  // take the whole pile into hand
	shMsgRestart = "restart" // host, from over
)

type shPlayer struct {
	name     string
	down     []int // face-down, hidden from EVERYONE until flipped
	up       []int // face-up, public
	hand     []int // private to the owner
	finished bool
	place    int // finishing position (1 = first out); 0 while still playing
}

type shitheadGame struct {
	out Outbox
	rng *rand.Rand

	players map[int]*shPlayer
	order   []int // seats in join order (turn order)

	phase    string
	deck     []int
	pile     []int // ranks played, in order (top is last)
	burned   int   // cards removed from play
	numDecks int

	cur      int  // index into order of the player to act
	dir      int  // +1 or -1
	again    bool // the current player burned and plays again
	handSize int  // the hand is refilled to this while the deck lasts (= stack size)

	placeNext int // next finishing position to assign
	winner    int // seat of the four-tens instant winner, or -1
	loser     int // seat of the shithead, or -1
}

func newShitheadGame(out Outbox, seed uint64) Game {
	return &shitheadGame{
		out:     out,
		rng:     rand.New(rand.NewPCG(seed, 0x452821e638d01377)),
		players: map[int]*shPlayer{},
		phase:   shLobby,
		dir:     1,
		winner:  -1,
		loser:   -1,
	}
}

// --- Game interface ---------------------------------------------------------

func (g *shitheadGame) AddPlayer(name, meta string) (int, bool) {
	seat := -1
	for s := 0; s < shMaxPlayers; s++ {
		if _, taken := g.players[s]; !taken {
			seat = s
			break
		}
	}
	if seat == -1 {
		return 0, false
	}
	g.players[seat] = &shPlayer{name: name}
	g.order = append(g.order, seat)
	sort.Ints(g.order)
	return seat, true
}

func (g *shitheadGame) RemovePlayer(seat int) {
	delete(g.players, seat)
	g.order = g.order[:0]
	for s := range g.players {
		g.order = append(g.order, s)
	}
	sort.Ints(g.order)
	g.broadcastViews()
}

func (g *shitheadGame) Roster() []RosterEntry {
	out := make([]RosterEntry, 0, len(g.players))
	for s, p := range g.players {
		out = append(out, RosterEntry{S: s, N: p.name})
	}
	return out
}

func (g *shitheadGame) WelcomeExtra() WelcomeExtra { return WelcomeExtra{} }
func (g *shitheadGame) Joined(int)                 { g.broadcastViews() }
func (g *shitheadGame) Dropped(int)                { g.broadcastViews() }
func (g *shitheadGame) ToLobby()                   { g.resetToLobby(); g.broadcastViews() }
func (g *shitheadGame) TickHz() int                { return 0 }
func (g *shitheadGame) Tick(time.Time)             {}

func (g *shitheadGame) Command(seat int, isHost bool, raw []byte) {
	var c struct {
		T     string `json:"t"`
		Cards []int  `json:"cards"`
		Slot  int    `json:"slot"`
	}
	if json.Unmarshal(raw, &c) != nil {
		return
	}
	if g.players[seat] == nil {
		return
	}
	slog.Debug("shithead command", "event", "cmd", "game", "shithead", "seat", seat, "cmd", c.T)

	switch c.T {
	case shMsgStart:
		if !isHost || g.phase != shLobby || len(g.players) < 2 {
			return
		}
		g.deal()
	case shMsgPlay:
		if g.phase == shPlay && g.isTurn(seat) {
			g.play(seat, c.Cards)
		}
	case shMsgFlip:
		if g.phase == shPlay && g.isTurn(seat) {
			g.flip(seat, c.Slot)
		}
	case shMsgPickup:
		if g.phase == shPlay && g.isTurn(seat) {
			g.pickup(seat)
		}
	case shMsgRestart:
		if isHost && g.phase == shOver {
			g.resetToLobby()
		}
	default:
		return
	}
	g.broadcastViews()
}

// --- setup ------------------------------------------------------------------

func (g *shitheadGame) deal() {
	g.numDecks = (len(g.players)-1)/6 + 1 // +1 deck per 6 players
	g.deck = g.deck[:0]
	for d := 0; d < g.numDecks; d++ {
		for rank := 2; rank <= 14; rank++ {
			for s := 0; s < 4; s++ { // four suits, suit ignored
				g.deck = append(g.deck, rank)
			}
		}
	}
	g.rng.Shuffle(len(g.deck), func(i, j int) { g.deck[i], g.deck[j] = g.deck[j], g.deck[i] })

	// Fewer players get bigger stacks: 2 players -> 5 each, 3 -> 4, 4+ -> 3.
	stack := 3
	switch len(g.players) {
	case 2:
		stack = 5
	case 3:
		stack = 4
	}
	g.handSize = stack
	for _, s := range g.order {
		p := g.players[s]
		p.finished, p.place = false, 0
		p.down = g.drawN(stack)
		p.up = g.drawN(stack)
		p.hand = g.drawN(stack)
		sort.Ints(p.up)
		sort.Ints(p.hand)
	}
	g.pile = g.pile[:0]
	g.burned = 0
	g.dir = 1
	g.again = false
	g.placeNext = 1
	g.winner, g.loser = -1, -1
	g.cur = 0
	g.phase = shPlay
}

func (g *shitheadGame) drawN(n int) []int {
	out := make([]int, 0, n)
	for i := 0; i < n && len(g.deck) > 0; i++ {
		out = append(out, g.deck[len(g.deck)-1])
		g.deck = g.deck[:len(g.deck)-1]
	}
	return out
}

func (g *shitheadGame) resetToLobby() {
	g.phase = shLobby
	for _, p := range g.players {
		p.down, p.up, p.hand = nil, nil, nil
		p.finished, p.place = false, 0
	}
	g.pile, g.deck, g.burned = nil, nil, 0
	g.winner, g.loser = -1, -1
}

// --- turn helpers -----------------------------------------------------------

func (g *shitheadGame) isTurn(seat int) bool {
	return len(g.order) > 0 && g.order[g.cur] == seat
}

func (g *shitheadGame) aliveCount() int {
	n := 0
	for _, p := range g.players {
		if !p.finished {
			n++
		}
	}
	return n
}

// advance moves to the next unfinished player in the current direction.
func (g *shitheadGame) advance() {
	g.again = false
	n := len(g.order)
	for i := 0; i < n; i++ {
		g.cur = (g.cur + g.dir + n) % n
		if !g.players[g.order[g.cur]].finished {
			return
		}
	}
}

// --- rules ------------------------------------------------------------------

// resolveTop returns the effective rank of the pile top and its index, skipping
// jacks (which copy the card beneath them). rank 0 / idx -1 means empty.
func resolveTop(pile []int) (rank, idx int) {
	i := len(pile) - 1
	for i >= 0 && pile[i] == shRankJack {
		i--
	}
	if i < 0 {
		return 0, -1
	}
	return pile[i], i
}

// playableRank reports whether a card of rank r may be played on the pile now.
func (g *shitheadGame) playableRank(r int) bool {
	if r == shRankReset || r == shRankBurn || r == shRankJack {
		return true // 2, 10 and J play on anything
	}
	top, idx := resolveTop(g.pile)
	if top == 0 {
		return true // empty base
	}
	if top == shRankSeven {
		under, _ := resolveTop(g.pile[:idx])
		if under == 0 {
			under = shRankSeven
		}
		return r <= under || r == shRankSeven
	}
	return r >= top
}

// source is the pile a player must currently play from.
func (g *shitheadGame) source(p *shPlayer) string {
	switch {
	case len(p.hand) > 0:
		return "hand"
	case len(p.up) > 0:
		return "up"
	default:
		return "down"
	}
}

func countOf(cards []int, r int) int {
	n := 0
	for _, c := range cards {
		if c == r {
			n++
		}
	}
	return n
}

func removeN(cards []int, r, n int) []int {
	out := cards[:0:0]
	out = append(out, cards...)
	for i := 0; i < len(out) && n > 0; {
		if out[i] == r {
			out = append(out[:i], out[i+1:]...)
			n--
		} else {
			i++
		}
	}
	return out
}

func (g *shitheadGame) play(seat int, cards []int) {
	p := g.players[seat]
	if len(cards) == 0 {
		return
	}
	rank := cards[0]
	for _, c := range cards {
		if c != rank {
			return // a move is one or more cards of the SAME rank
		}
	}
	src := g.source(p)
	if src == "down" {
		return // face-down cards are played blind via flip
	}
	pool := p.hand
	if src == "up" {
		pool = p.up
	}
	if countOf(pool, rank) < len(cards) {
		return
	}
	if !g.playableRank(rank) {
		return
	}
	if src == "hand" {
		p.hand = removeN(p.hand, rank, len(cards))
	} else {
		p.up = removeN(p.up, rank, len(cards))
	}
	for i := 0; i < len(cards); i++ {
		g.pile = append(g.pile, rank)
	}
	g.resolvePlay(seat, rank, len(cards), src)
}

func (g *shitheadGame) flip(seat, slot int) {
	p := g.players[seat]
	if g.source(p) != "down" || slot < 0 || slot >= len(p.down) {
		return
	}
	r := p.down[slot]
	p.down = append(p.down[:slot], p.down[slot+1:]...)
	if g.playableRank(r) {
		g.pile = append(g.pile, r)
		g.resolvePlay(seat, r, 1, "down")
		return
	}
	// unplayable blind flip: pick up the pile plus this card
	g.pile = append(g.pile, r)
	p.hand = append(p.hand, g.pile...)
	g.pile = g.pile[:0]
	sort.Ints(p.hand)
	g.advance()
}

func (g *shitheadGame) pickup(seat int) {
	p := g.players[seat]
	p.hand = append(p.hand, g.pile...)
	g.pile = g.pile[:0]
	sort.Ints(p.hand)
	g.advance()
}

// resolvePlay applies the effects of a just-played run of `count` cards of rank.
func (g *shitheadGame) resolvePlay(seat, rank, count int, src string) {
	p := g.players[seat]
	// four 10s in one move wins the whole game.
	if rank == shRankBurn && count == 4 {
		g.winner = seat
		g.phase = shOver
		return
	}
	if src == "hand" {
		for len(p.hand) < g.handSize && len(g.deck) > 0 {
			p.hand = append(p.hand, g.drawN(1)...)
		}
		sort.Ints(p.hand)
	}
	if rank == shRankEight {
		g.dir = -g.dir
	}
	burn := rank == shRankBurn || g.fourOfAKindTop()
	if burn {
		g.burned += len(g.pile)
		g.pile = g.pile[:0]
		g.again = true
	}
	g.checkFinish(seat)
	if g.phase == shOver {
		return
	}
	if burn && !p.finished {
		return // same player goes again on a burn
	}
	g.advance()
}

// fourOfAKindTop reports whether the top four cards share a rank (jacks copying).
func (g *shitheadGame) fourOfAKindTop() bool {
	top, _ := resolveTop(g.pile)
	if top == 0 {
		return false
	}
	cnt := 0
	for i := len(g.pile) - 1; i >= 0; i-- {
		r := g.pile[i]
		if r == shRankJack {
			r = top
		}
		if r == top {
			cnt++
		} else {
			break
		}
	}
	return cnt >= 4
}

func (g *shitheadGame) checkFinish(seat int) {
	p := g.players[seat]
	if len(p.hand) != 0 || len(p.up) != 0 || len(p.down) != 0 {
		return
	}
	p.finished = true
	p.place = g.placeNext
	g.placeNext++
	if g.aliveCount() == 1 {
		for _, s := range g.order {
			if !g.players[s].finished {
				g.loser = s
			}
		}
		g.phase = shOver
	}
}

// --- per-seat views ---------------------------------------------------------

type shSeatDTO struct {
	S        int    `json:"s"`
	N        string `json:"n"`
	Up       []int  `json:"up"`
	Hand     int    `json:"hand"` // count only (private)
	Down     int    `json:"down"` // count only
	Finished bool   `json:"fin,omitempty"`
	Place    int    `json:"place,omitempty"`
	Gone     bool   `json:"gone,omitempty"`
}

type shView struct {
	T        string      `json:"t"` // "state"
	Phase    string      `json:"ph"`
	Cur      int         `json:"cur"`  // seat to act
	Dir      int         `json:"dir"`  // +1 / -1
	Deck     int         `json:"deck"` // cards left to draw
	Burned   int         `json:"burned"`
	Pile     []int       `json:"pile"` // ranks, top last (for display)
	Need     int         `json:"need"` // required rank for the comparison (0 = any)
	Low      bool        `json:"low"`  // true if you must play EQUAL OR LOWER (after a 7)
	You      int         `json:"you"`
	YourHand []int       `json:"yourHand"`
	YourUp   []int       `json:"yourUp"`
	YourDown int         `json:"yourDown"`
	Source   string      `json:"source"`   // hand | up | down
	Playable []int       `json:"playable"` // distinct ranks you can play now
	Winner   int         `json:"winner"`
	Loser    int         `json:"loser"`
	Seats    []shSeatDTO `json:"seats"`
}

func (g *shitheadGame) viewFor(seat int) shView {
	v := shView{
		T: MsgState, Phase: g.phase, Dir: g.dir, Deck: len(g.deck), Burned: g.burned,
		Pile: append([]int{}, g.pile...), You: seat, Winner: g.winner, Loser: g.loser,
	}
	if len(g.order) > 0 {
		v.Cur = g.order[g.cur]
	}
	// comparison hint for the client
	top, idx := resolveTop(g.pile)
	if top == shRankSeven {
		under, _ := resolveTop(g.pile[:idx])
		if under == 0 {
			under = shRankSeven
		}
		v.Need, v.Low = under, true
	} else {
		v.Need = top
	}
	if me := g.players[seat]; me != nil {
		v.YourHand = append([]int{}, me.hand...)
		v.YourUp = append([]int{}, me.up...)
		v.YourDown = len(me.down)
		v.Source = g.source(me)
		seen := map[int]bool{}
		pool := me.hand
		if v.Source == "up" {
			pool = me.up
		}
		if v.Source != "down" && g.phase == shPlay && g.isTurn(seat) {
			for _, r := range pool {
				if !seen[r] && g.playableRank(r) {
					seen[r] = true
					v.Playable = append(v.Playable, r)
				}
			}
			sort.Ints(v.Playable)
		}
	}
	if v.Playable == nil {
		v.Playable = []int{}
	}
	connected := map[int]bool{}
	for _, s := range g.out.Seats() {
		connected[s] = true
	}
	for _, s := range g.order {
		p := g.players[s]
		v.Seats = append(v.Seats, shSeatDTO{
			S: s, N: p.name, Up: append([]int{}, p.up...), Hand: len(p.hand), Down: len(p.down),
			Finished: p.finished, Place: p.place, Gone: !connected[s],
		})
	}
	return v
}

func (g *shitheadGame) broadcastViews() {
	for _, seat := range g.out.Seats() {
		g.out.Send(seat, g.viewFor(seat))
	}
}
