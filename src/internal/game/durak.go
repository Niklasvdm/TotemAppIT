package game

import (
	"encoding/json"
	"log/slog"
	"math/rand/v2"
	"sort"
	"time"
)

// durakGame is Durak ("fool"), the Russian attack/defend shedding game. It
// backs two registered slugs that share this code: "durak" is the throw-in +
// transfer (perevodnoy) variant (allowXfer true), "durak-classic" is plain
// throw-in Durak (podkidnoy) with transfers switched off. Suits matter here
// (one suit is
// trump), so a card is a {rank, suit} pair; ranks run 6..14 (J=11 Q=12 K=13
// A=14). The deck is 36 cards (6..A x 4 suits); with many players we add a
// whole deck per 6 so it scales past the usual six-handed table.
//
// A bout has an attacker and the player to their left as defender. The attacker
// opens with one card; attacker and any other player may then THROW IN further
// cards, but only of ranks already on the table, up to six (and never more than
// the defender can cover). The defender either:
//
//   - BEATS each attack with a higher card of the same suit, or any trump on a
//     non-trump (or a higher trump on a trump). When every attack is beaten and
//     the attackers are done, the cards are discarded ("beaten off") and the
//     defender becomes the next attacker.
//   - TAKES the whole table into hand. The turn then skips them: the player to
//     their left attacks next.
//   - TRANSFERS (perevodnoy): before any card is beaten, and while every attack
//     shares one rank, the defender adds a card of that rank and passes the
//     defence to the next player.
//
// After each bout, players draw back up to six (attacker first, defender last)
// while the deck lasts; the turned trump card is drawn last. Once the deck is
// empty, emptying your hand puts you out; the last player still holding cards is
// the durak. Event-driven (TickHz 0), per-seat private views (your hand is
// yours; everyone else sees only your card count).

const (
	duMaxPlayers = 12
	duMaxTable   = 6 // most attacking cards in one bout
	duTrump      = -1
)

const (
	duLobby = "lobby"
	duPlay  = "play"
	duOver  = "over"
)

const (
	duMsgStart    = "start"
	duMsgAttack   = "attack"   // {cards:[{r,s}...]} lead / throw in
	duMsgDefend   = "defend"   // {idx, card:{r,s}} beat attack #idx
	duMsgTake     = "take"     // defender takes the table
	duMsgTransfer = "transfer" // {card:{r,s}} perevodnoy
	duMsgDone     = "done"     // attacker: nothing more to add, beat it off
	duMsgRestart  = "restart"  // host, from over
)

type duCard struct {
	R int `json:"r"`
	S int `json:"s"`
}

type duPlayer struct {
	name string
	hand []duCard
	out  bool // emptied their hand after the deck ran dry
}

type durakGame struct {
	out Outbox
	rng *rand.Rand

	players map[int]*duPlayer
	order   []int

	phase    string
	deck     []duCard // draw from the end; the trump card sits at index 0 (drawn last)
	trump    int      // trump suit (0..3)
	numDecks int

	attacker int // index into order
	defender int // index into order
	atk      []duCard
	def      []duCard // def[i] beats atk[i]; R==0 means still undefended

	loser int // seat of the durak, or -1 (-1 also = drawn/none)

	allowXfer bool // perevodnoy transfer enabled ("durak"); false for "durak-classic"
}

func newDurakGame(out Outbox, seed uint64) Game        { return newDurak(out, seed, true) }
func newDurakClassicGame(out Outbox, seed uint64) Game { return newDurak(out, seed, false) }

func newDurak(out Outbox, seed uint64, allowXfer bool) Game {
	return &durakGame{
		out:       out,
		rng:       rand.New(rand.NewPCG(seed, 0x9e3779b97f4a7c15)),
		players:   map[int]*duPlayer{},
		phase:     duLobby,
		loser:     -1,
		allowXfer: allowXfer,
	}
}

// --- Game interface ---------------------------------------------------------

func (g *durakGame) AddPlayer(name, meta string) (int, bool) {
	seat := -1
	for s := 0; s < duMaxPlayers; s++ {
		if _, taken := g.players[s]; !taken {
			seat = s
			break
		}
	}
	if seat == -1 {
		return 0, false
	}
	g.players[seat] = &duPlayer{name: name}
	g.order = append(g.order, seat)
	sort.Ints(g.order)
	return seat, true
}

func (g *durakGame) RemovePlayer(seat int) {
	delete(g.players, seat)
	g.order = g.order[:0]
	for s := range g.players {
		g.order = append(g.order, s)
	}
	sort.Ints(g.order)
	g.broadcastViews()
}

func (g *durakGame) Roster() []RosterEntry {
	out := make([]RosterEntry, 0, len(g.players))
	for s, p := range g.players {
		out = append(out, RosterEntry{S: s, N: p.name})
	}
	return out
}

func (g *durakGame) WelcomeExtra() WelcomeExtra { return WelcomeExtra{} }
func (g *durakGame) Joined(int)                 { g.broadcastViews() }
func (g *durakGame) Dropped(int)                { g.broadcastViews() }
func (g *durakGame) ToLobby()                   { g.resetToLobby(); g.broadcastViews() }
func (g *durakGame) TickHz() int                { return 0 }
func (g *durakGame) Tick(time.Time)             {}

func (g *durakGame) Command(seat int, isHost bool, raw []byte) {
	var c struct {
		T     string   `json:"t"`
		Cards []duCard `json:"cards"`
		Card  duCard   `json:"card"`
		Idx   int      `json:"idx"`
	}
	if json.Unmarshal(raw, &c) != nil {
		return
	}
	if g.players[seat] == nil {
		return
	}
	slog.Debug("durak command", "event", "cmd", "game", "durak", "seat", seat, "cmd", c.T)

	switch c.T {
	case duMsgStart:
		if !isHost || g.phase != duLobby || len(g.players) < 2 {
			return
		}
		g.deal()
	case duMsgAttack:
		if g.phase == duPlay {
			g.attack(seat, c.Cards)
		}
	case duMsgDefend:
		if g.phase == duPlay {
			g.defend(seat, c.Idx, c.Card)
		}
	case duMsgTake:
		if g.phase == duPlay {
			g.take(seat)
		}
	case duMsgTransfer:
		if g.phase == duPlay {
			g.transfer(seat, c.Card)
		}
	case duMsgDone:
		if g.phase == duPlay {
			g.done(seat)
		}
	case duMsgRestart:
		if isHost && g.phase == duOver {
			g.resetToLobby()
		}
	default:
		return
	}
	g.broadcastViews()
}

// --- setup ------------------------------------------------------------------

func (g *durakGame) deal() {
	g.numDecks = (len(g.players)-1)/6 + 1 // +1 deck per 6 players
	g.deck = g.deck[:0]
	for d := 0; d < g.numDecks; d++ {
		for rank := 6; rank <= 14; rank++ {
			for s := 0; s < 4; s++ {
				g.deck = append(g.deck, duCard{R: rank, S: s})
			}
		}
	}
	g.rng.Shuffle(len(g.deck), func(i, j int) { g.deck[i], g.deck[j] = g.deck[j], g.deck[i] })
	g.trump = g.deck[0].S // the bottom card, turned face up, is drawn last

	for _, s := range g.order {
		p := g.players[s]
		p.out = false
		p.hand = g.drawN(6)
		g.sortHand(p)
	}
	g.atk, g.def = nil, nil
	g.loser = -1
	// First attacker: lowest trump holder, else seat order[0]. Keep it simple and
	// deterministic: order[0] attacks, order[1] defends.
	g.attacker = 0
	g.defender = g.nextAlive(0)
	g.phase = duPlay
}

func (g *durakGame) drawN(n int) []duCard {
	out := make([]duCard, 0, n)
	for i := 0; i < n && len(g.deck) > 0; i++ {
		out = append(out, g.deck[len(g.deck)-1])
		g.deck = g.deck[:len(g.deck)-1]
	}
	return out
}

func (g *durakGame) resetToLobby() {
	g.phase = duLobby
	for _, p := range g.players {
		p.hand, p.out = nil, false
	}
	g.deck, g.atk, g.def = nil, nil, nil
	g.loser = -1
}

// --- helpers ----------------------------------------------------------------

// sortHand orders a hand: non-trumps by rank, then trumps by rank, for a tidy UI.
func (g *durakGame) sortHand(p *duPlayer) {
	sort.Slice(p.hand, func(i, j int) bool {
		ti, tj := p.hand[i].S == g.trump, p.hand[j].S == g.trump
		if ti != tj {
			return !ti // non-trumps first
		}
		if p.hand[i].S != p.hand[j].S {
			return p.hand[i].S < p.hand[j].S
		}
		return p.hand[i].R < p.hand[j].R
	})
}

func (g *durakGame) atkSeat() int         { return g.order[g.attacker] }
func (g *durakGame) defSeat() int         { return g.order[g.defender] }
func (g *durakGame) defPlayer() *duPlayer { return g.players[g.defSeat()] }

// nextAlive returns the next index (clockwise) whose player still has cards.
func (g *durakGame) nextAlive(idx int) int {
	n := len(g.order)
	for i := 0; i < n; i++ {
		idx = (idx + 1) % n
		if !g.players[g.order[idx]].out {
			return idx
		}
	}
	return idx
}

// beats reports whether d beats a (same suit higher, or trump over non-trump,
// or higher trump over trump).
func (g *durakGame) beats(d, a duCard) bool {
	if d.S == a.S {
		return d.R > a.R
	}
	return d.S == g.trump && a.S != g.trump
}

func sameCard(a, b duCard) bool { return a.R == b.R && a.S == b.S }

// hasCard reports the index of a card in a hand, or -1.
func hasCard(hand []duCard, c duCard) int {
	for i, h := range hand {
		if sameCard(h, c) {
			return i
		}
	}
	return -1
}

func (g *durakGame) takeFromHand(p *duPlayer, c duCard) bool {
	i := hasCard(p.hand, c)
	if i < 0 {
		return false
	}
	p.hand = append(p.hand[:i], p.hand[i+1:]...)
	return true
}

// undefended counts attacks with no beat yet.
func (g *durakGame) undefended() int {
	n := 0
	for _, d := range g.def {
		if d.R == 0 {
			n++
		}
	}
	return n
}

// maxAtk is the ceiling on the number of attacking cards this bout: six, and
// never more than the defender could cover (their hand plus cards already
// beaten, i.e. the hand they started the bout with).
func (g *durakGame) maxAtk() int {
	beaten := len(g.atk) - g.undefended()
	m := len(g.defPlayer().hand) + beaten
	if m > duMaxTable {
		m = duMaxTable
	}
	return m
}

// rankOnTable reports whether a rank already appears among the table cards.
func (g *durakGame) rankOnTable(r int) bool {
	for _, c := range g.atk {
		if c.R == r {
			return true
		}
	}
	for _, c := range g.def {
		if c.R == r {
			return true
		}
	}
	return false
}

// --- actions ----------------------------------------------------------------

func (g *durakGame) attack(seat int, cards []duCard) {
	if len(cards) == 0 || seat == g.defSeat() {
		return
	}
	p := g.players[seat]
	if p == nil || p.out {
		return
	}
	opening := len(g.atk) == 0
	if opening {
		// Only the attacker opens, and with a single card.
		if seat != g.atkSeat() || len(cards) != 1 {
			return
		}
	}
	// Validate the whole batch against the current table before mutating.
	room := g.maxAtk() - len(g.atk)
	if len(cards) > room {
		return
	}
	for _, c := range cards {
		if hasCard(p.hand, c) < 0 {
			return
		}
		if !opening && !g.rankOnTable(c.R) {
			return
		}
	}
	for _, c := range cards {
		g.takeFromHand(p, c)
		g.atk = append(g.atk, c)
		g.def = append(g.def, duCard{})
	}
}

func (g *durakGame) defend(seat, idx int, card duCard) {
	if seat != g.defSeat() {
		return
	}
	if idx < 0 || idx >= len(g.atk) || g.def[idx].R != 0 {
		return
	}
	p := g.players[seat]
	if hasCard(p.hand, card) < 0 || !g.beats(card, g.atk[idx]) {
		return
	}
	g.takeFromHand(p, card)
	g.def[idx] = card
}

func (g *durakGame) transfer(seat int, card duCard) {
	if !g.allowXfer || seat != g.defSeat() || len(g.atk) == 0 {
		return
	}
	// Only before any beat, and only when every attack shares one rank.
	r := g.atk[0].R
	for i := range g.atk {
		if g.def[i].R != 0 || g.atk[i].R != r {
			return
		}
	}
	if card.R != r {
		return
	}
	p := g.players[seat]
	if hasCard(p.hand, card) < 0 {
		return
	}
	next := g.nextAlive(g.defender)
	if next == g.defender {
		return
	}
	// The new defender must be able to cover the (now larger) attack.
	if len(g.players[g.order[next]].hand) < len(g.atk)+1 {
		return
	}
	g.takeFromHand(p, card)
	g.atk = append(g.atk, card)
	g.def = append(g.def, duCard{})
	g.defender = next
	if g.defender == g.attacker {
		g.attacker = g.nextAlive(g.attacker)
	}
}

func (g *durakGame) take(seat int) {
	if seat != g.defSeat() || len(g.atk) == 0 {
		return
	}
	p := g.players[seat]
	for i := range g.atk {
		p.hand = append(p.hand, g.atk[i])
		if g.def[i].R != 0 {
			p.hand = append(p.hand, g.def[i])
		}
	}
	g.sortHand(p)
	// Defender took: they are skipped. The player after the defender attacks.
	g.atk, g.def = nil, nil
	g.drawUp()
	start := g.nextAlive(g.defender)
	g.beginBout(start)
}

// done ends a bout as "beaten off": every attack must be covered, and the caller
// must be an attacker (not the defender). Cards go to the discard.
func (g *durakGame) done(seat int) {
	if seat == g.defSeat() || len(g.atk) == 0 || g.undefended() > 0 {
		return
	}
	if g.players[seat] == nil || g.players[seat].out {
		return
	}
	g.atk, g.def = nil, nil // beaten off -> discard pile (out of play)
	g.drawUp()
	// Defender survived: they become the next attacker.
	g.beginBout(g.defender)
}

// drawUp refills hands to six, attacker first then clockwise, defender last,
// while the deck lasts.
func (g *durakGame) drawUp() {
	n := len(g.order)
	seq := make([]int, 0, n)
	for i := 0; i < n; i++ {
		idx := (g.attacker + i) % n
		if idx == g.defender {
			continue
		}
		seq = append(seq, idx)
	}
	seq = append(seq, g.defender)
	for _, idx := range seq {
		p := g.players[g.order[idx]]
		if p.out {
			continue
		}
		for len(p.hand) < 6 && len(g.deck) > 0 {
			p.hand = append(p.hand, g.drawN(1)...)
		}
		g.sortHand(p)
	}
}

// beginBout sets the attacker (first alive from `from`) and defender, marking any
// newly-empty players out, then checks for the end of the game.
func (g *durakGame) beginBout(from int) {
	// Anyone empty-handed with no deck left is out.
	if len(g.deck) == 0 {
		for _, s := range g.order {
			if len(g.players[s].hand) == 0 {
				g.players[s].out = true
			}
		}
	}
	if g.endIfOver() {
		return
	}
	// First alive at or after `from`.
	n := len(g.order)
	for i := 0; i < n; i++ {
		idx := (from + i) % n
		if !g.players[g.order[idx]].out {
			g.attacker = idx
			break
		}
	}
	g.defender = g.nextAlive(g.attacker)
}

// endIfOver ends the game when at most one player still holds cards.
func (g *durakGame) endIfOver() bool {
	alive := 0
	last := -1
	for _, s := range g.order {
		if !g.players[s].out {
			alive++
			last = s
		}
	}
	if alive <= 1 {
		if alive == 1 {
			g.loser = last // the lone card-holder is the durak
		} else {
			g.loser = -1 // everyone went out together: a draw
		}
		g.phase = duOver
		return true
	}
	return false
}

// --- per-seat views ---------------------------------------------------------

type duSeatDTO struct {
	S    int    `json:"s"`
	N    string `json:"n"`
	Hand int    `json:"hand"`
	Out  bool   `json:"out,omitempty"`
	Gone bool   `json:"gone,omitempty"`
}

type duView struct {
	T        string      `json:"t"` // "state"
	Phase    string      `json:"ph"`
	Trump    int         `json:"trump"`     // trump suit
	TrumpTop *duCard     `json:"trumpCard"` // the turned card (nil once drawn)
	Deck     int         `json:"deck"`
	You      int         `json:"you"`
	Attacker int         `json:"attacker"` // seat
	Defender int         `json:"defender"` // seat
	Atk      []duCard    `json:"atk"`
	Def      []duCard    `json:"def"` // def[i].r==0 => undefended
	YourHand []duCard    `json:"yourHand"`
	Role     string      `json:"role"` // attack | defend | watch
	CanTake  bool        `json:"canTake"`
	CanXfer  bool        `json:"canXfer"`
	CanDone  bool        `json:"canDone"`
	Loser    int         `json:"loser"`
	Seats    []duSeatDTO `json:"seats"`
}

func (g *durakGame) viewFor(seat int) duView {
	v := duView{
		T: MsgState, Phase: g.phase, Trump: g.trump, Deck: len(g.deck), You: seat, Loser: g.loser,
		Atk: append([]duCard{}, g.atk...), Def: append([]duCard{}, g.def...),
	}
	if g.phase != duLobby && len(g.deck) > 0 {
		tc := g.deck[0] // the trump card is drawn last
		v.TrumpTop = &tc
	}
	if g.phase == duPlay {
		v.Attacker, v.Defender = g.atkSeat(), g.defSeat()
	}
	if me := g.players[seat]; me != nil {
		v.YourHand = append([]duCard{}, me.hand...)
		if g.phase == duPlay && !me.out {
			switch {
			case seat == g.defSeat():
				v.Role = "defend"
				v.CanTake = len(g.atk) > 0
				v.CanXfer = g.canTransfer(seat)
			case seat == g.atkSeat() || len(g.atk) > 0:
				v.Role = "attack"
				v.CanDone = seat != g.defSeat() && len(g.atk) > 0 && g.undefended() == 0
			default:
				v.Role = "watch"
			}
		} else {
			v.Role = "watch"
		}
	}
	if v.YourHand == nil {
		v.YourHand = []duCard{}
	}
	connected := map[int]bool{}
	for _, s := range g.out.Seats() {
		connected[s] = true
	}
	for _, s := range g.order {
		p := g.players[s]
		v.Seats = append(v.Seats, duSeatDTO{S: s, N: p.name, Hand: len(p.hand), Out: p.out, Gone: !connected[s]})
	}
	return v
}

// canTransfer mirrors the guard in transfer() for the view (ignores the specific
// card): defender, nothing beaten yet, all attacks one rank, a next defender who
// can cover, and a matching-rank card in hand.
func (g *durakGame) canTransfer(seat int) bool {
	if !g.allowXfer || seat != g.defSeat() || len(g.atk) == 0 {
		return false
	}
	r := g.atk[0].R
	for i := range g.atk {
		if g.def[i].R != 0 || g.atk[i].R != r {
			return false
		}
	}
	next := g.nextAlive(g.defender)
	if next == g.defender || len(g.players[g.order[next]].hand) < len(g.atk)+1 {
		return false
	}
	for _, c := range g.players[seat].hand {
		if c.R == r {
			return true
		}
	}
	return false
}

func (g *durakGame) broadcastViews() {
	for _, seat := range g.out.Seats() {
		g.out.Send(seat, g.viewFor(seat))
	}
}
