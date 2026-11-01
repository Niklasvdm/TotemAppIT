package game

import (
	"encoding/json"
	"log/slog"
	"math/rand/v2"
	"sort"
	"time"
)

// questionsGame is a conversation / prompt-deck game: a drawn question is shown
// to the whole room, the party talks it over, then anyone draws the next one.
// There is no winner and no secret per-seat state, so unlike Codenames or Love
// Letter every seat sees the same view. An optional category filter narrows the
// draw; a no-repeat set keeps a session from showing the same prompt twice until
// the pool is exhausted.
//
// The catalogue lives in the DB (seeded from data/questions.json). A Game has no
// DB handle, so totemd loads the active catalogue into a package-level deck once
// at startup (SetQuestionDeck) and each room draws from a snapshot of it. Likes,
// dislikes and suggestions are runtime state and travel over the HTTP endpoints
// (POST /api/v1/questions/{slug}/vote and /question-suggestions), not the socket,
// because only the HTTP layer can reach the store. Event-driven (TickHz 0).

const qMaxPlayers = 12

const (
	qLobby = "lobby"
	qPlay  = "play"
)

const (
	qMsgStart = "start" // host — leave the lobby, draw the first question
	qMsgDraw  = "draw"  // any seat — draw the next question (optional {category})
	qMsgReset = "reset" // host — back to the lobby
)

// qCategoryOrder is the canonical display order of the categories (personal
// piles, then topic piles, then the adult tier). The view only advertises those
// actually present in the loaded deck; the client groups them for display.
var qCategoryOrder = []string{
	"icebreaker", "getting-to-know-you", "deep", "relationship", "know-yourself", "playful",
	"science-tech", "society-history", "culture", "big-questions",
	"intimate",
}

// qAdultCategories are the 18+ categories excluded from a draw when the drawer
// has SFW mode on (and from a random draw).
var qAdultCategories = map[string]bool{"intimate": true}

// QuestionCard is one prompt the Questions game can draw. It mirrors a row of the
// question table, text carried per language (English seeded first; it/nl follow).
type QuestionCard struct {
	Slug     string
	Category string
	Depth    string
	TextEN   string
	TextIT   string
	TextNL   string
}

// questionDeck is the catalogue every Questions room draws from. It is installed
// once at startup and treated as read-only afterwards.
var questionDeck []QuestionCard

// SetQuestionDeck installs the catalogue the Questions game draws from. totemd
// calls it once after the store is migrated and seeded; each new room copies the
// current deck at construction, so a later call never mutates a live room.
func SetQuestionDeck(cards []QuestionCard) { questionDeck = cards }

type qPlayer struct {
	name string
}

type questionsGame struct {
	out Outbox
	rng *rand.Rand

	players map[int]*qPlayer

	deck   []QuestionCard // snapshot of questionDeck at construction
	phase  string
	filter string       // current category filter ("" = any)
	cur    int          // index into deck of the current question, -1 if none
	seen   map[int]bool // drawn indices this session, for no-repeat
	drawn  int          // how many prompts drawn this session
}

func newQuestionsGame(out Outbox, seed uint64) Game {
	return &questionsGame{
		out:     out,
		rng:     rand.New(rand.NewPCG(seed, 0x9e3779b97f4a7c15)),
		players: map[int]*qPlayer{},
		deck:    append([]QuestionCard{}, questionDeck...),
		phase:   qLobby,
		cur:     -1,
		seen:    map[int]bool{},
	}
}

// --- Game interface ---------------------------------------------------------

func (g *questionsGame) AddPlayer(name, meta string) (int, bool) {
	seat := -1
	for s := 0; s < qMaxPlayers; s++ {
		if _, taken := g.players[s]; !taken {
			seat = s
			break
		}
	}
	if seat == -1 {
		return 0, false
	}
	g.players[seat] = &qPlayer{name: name}
	return seat, true
}

func (g *questionsGame) RemovePlayer(seat int) {
	delete(g.players, seat)
	g.broadcastViews()
}

func (g *questionsGame) Roster() []RosterEntry {
	out := make([]RosterEntry, 0, len(g.players))
	for s, p := range g.players {
		out = append(out, RosterEntry{S: s, N: p.name})
	}
	return out
}

func (g *questionsGame) WelcomeExtra() WelcomeExtra { return WelcomeExtra{} }
func (g *questionsGame) Joined(int)                 { g.broadcastViews() }
func (g *questionsGame) Dropped(int)                { g.broadcastViews() }
func (g *questionsGame) ToLobby()                   { g.resetToLobby(); g.broadcastViews() }
func (g *questionsGame) TickHz() int                { return 0 }
func (g *questionsGame) Tick(time.Time)             {}

func (g *questionsGame) Command(seat int, isHost bool, raw []byte) {
	var c struct {
		T        string `json:"t"`
		Category string `json:"category"`
		SFW      bool   `json:"sfw"` // drawer's SFW toggle: exclude adult categories
	}
	if json.Unmarshal(raw, &c) != nil {
		return
	}
	if g.players[seat] == nil {
		return
	}
	slog.Debug("questions command", "event", "cmd", "game", "questions", "seat", seat, "cmd", c.T)

	switch c.T {
	case qMsgStart:
		if !isHost || g.phase != qLobby || len(g.deck) == 0 {
			return
		}
		// Enter play with no card yet: the table draws the first one by clicking
		// a category pile (or the random Next button).
		g.phase = qPlay
		g.filter = ""
		g.cur = -1
		g.seen = map[int]bool{}
		g.drawn = 0

	case qMsgDraw:
		if g.phase != qPlay {
			return
		}
		// A draw may also change the category filter for subsequent draws.
		cat := g.validFilter(c.Category)
		if c.SFW && qAdultCategories[cat] { // SFW drawer can't pull an adult pile
			return
		}
		g.filter = cat
		g.draw(c.SFW)

	case qMsgReset:
		if !isHost || g.phase == qLobby {
			return
		}
		g.resetToLobby()

	default:
		return
	}
	g.broadcastViews()
}

// --- rules ------------------------------------------------------------------

// validFilter keeps a category only if the loaded deck actually has it; anything
// else (including "") means "any category".
func (g *questionsGame) validFilter(cat string) string {
	for _, c := range g.deck {
		if c.Category == cat {
			return cat
		}
	}
	return ""
}

// pool is the indices of deck cards matching the current filter. With sfw set, a
// random (unfiltered) draw skips the adult categories.
func (g *questionsGame) pool(sfw bool) []int {
	out := make([]int, 0, len(g.deck))
	for i, c := range g.deck {
		if sfw && g.filter == "" && qAdultCategories[c.Category] {
			continue
		}
		if g.filter == "" || c.Category == g.filter {
			out = append(out, i)
		}
	}
	return out
}

// draw picks the next prompt from the filtered pool, avoiding repeats until the
// pool is used up, then reshuffling that pool.
func (g *questionsGame) draw(sfw bool) {
	pool := g.pool(sfw)
	if len(pool) == 0 {
		g.cur = -1
		return
	}
	avail := make([]int, 0, len(pool))
	for _, i := range pool {
		if !g.seen[i] {
			avail = append(avail, i)
		}
	}
	if len(avail) == 0 { // pool exhausted: forget it and start it over
		for _, i := range pool {
			delete(g.seen, i)
		}
		avail = append(avail, pool...)
	}
	pick := avail[g.rng.IntN(len(avail))]
	g.seen[pick] = true
	g.cur = pick
	g.drawn++
}

func (g *questionsGame) resetToLobby() {
	g.phase = qLobby
	g.filter = ""
	g.cur = -1
	g.seen = map[int]bool{}
	g.drawn = 0
}

// categoriesPresent returns the canonical-ordered categories the deck contains.
func (g *questionsGame) categoriesPresent() []string {
	have := g.categoryCounts()
	out := make([]string, 0, len(qCategoryOrder))
	for _, c := range qCategoryOrder {
		if have[c] > 0 {
			out = append(out, c)
		}
	}
	return out
}

// categoryCounts is how many cards the deck holds per category.
func (g *questionsGame) categoryCounts() map[string]int {
	counts := map[string]int{}
	for _, c := range g.deck {
		counts[c.Category]++
	}
	return counts
}

// --- views ------------------------------------------------------------------

type qRosterEntry struct {
	S    int    `json:"s"`
	N    string `json:"n"`
	Gone bool   `json:"gone,omitempty"`
}

type qQuestionDTO struct {
	Slug     string `json:"slug"`
	Category string `json:"category"`
	Depth    string `json:"depth"`
	TextEN   string `json:"textEn"`
	TextIT   string `json:"textIt"`
	TextNL   string `json:"textNl"`
}

type qView struct {
	T          string         `json:"t"` // "state"
	Phase      string         `json:"ph"`
	Filter     string         `json:"filter"`     // active category filter, "" = any
	Drawn      int            `json:"drawn"`      // prompts shown this session
	Pool       int            `json:"pool"`       // cards available under the current filter
	Categories []string       `json:"categories"` // categories present in the deck
	Counts     map[string]int `json:"counts"`     // cards per category, for the pile labels
	Question   *qQuestionDTO  `json:"question"`   // nil until a card is drawn
	You        int            `json:"you"`
	Roster     []qRosterEntry `json:"roster"`
}

func (g *questionsGame) viewFor(seat int) qView {
	v := qView{
		T:          MsgState,
		Phase:      g.phase,
		Filter:     g.filter,
		Drawn:      g.drawn,
		Pool:       len(g.pool(false)),
		Categories: g.categoriesPresent(),
		Counts:     g.categoryCounts(),
		You:        seat,
	}
	if g.cur >= 0 && g.cur < len(g.deck) {
		c := g.deck[g.cur]
		v.Question = &qQuestionDTO{
			Slug: c.Slug, Category: c.Category, Depth: c.Depth,
			TextEN: c.TextEN, TextIT: c.TextIT, TextNL: c.TextNL,
		}
	}
	connected := map[int]bool{}
	for _, s := range g.out.Seats() {
		connected[s] = true
	}
	seats := make([]int, 0, len(g.players))
	for s := range g.players {
		seats = append(seats, s)
	}
	sort.Ints(seats)
	for _, s := range seats {
		v.Roster = append(v.Roster, qRosterEntry{S: s, N: g.players[s].name, Gone: !connected[s]})
	}
	if v.Roster == nil {
		v.Roster = []qRosterEntry{}
	}
	return v
}

func (g *questionsGame) broadcastViews() {
	for _, seat := range g.out.Seats() {
		g.out.Send(seat, g.viewFor(seat))
	}
}
