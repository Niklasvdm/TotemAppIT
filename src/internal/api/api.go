// Package api is the HTTP transport: it maps requests to Catalog calls and
// domain values to JSON DTOs. It knows nothing about SQL or encryption.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/Niklasvdm/TotemAppIT/internal/game"
	"github.com/Niklasvdm/TotemAppIT/internal/store"
)

// slugRe guards the image file path against traversal: slugs are lowercase
// letters, digits and hyphens only.
var slugRe = regexp.MustCompile(`^[a-z0-9-]+$`)

// Catalog is the slice of the data layer the API consumes. *store.Store
// satisfies it; tests supply a fake. (Interface defined by the consumer.)
type Catalog interface {
	ListAnimals(ctx context.Context, f store.Filter) ([]store.Animal, error)
	GetAnimal(ctx context.Context, slug, lang string) (*store.AnimalDetail, error)
	Similar(ctx context.Context, slug, lang string, limit int) ([]store.Animal, error)
	SimilarByTraits(ctx context.Context, include, exclude []string, lang string, limit int) ([]store.Animal, error)
	ListTraits(ctx context.Context, lang string) ([]store.Trait, error)
	AddSuggestion(ctx context.Context, name, note string) error
	AddReport(ctx context.Context, slug, reason, note string) error
	AddGameReport(ctx context.Context, gameSlug, reason, note string) error
	ListQuestions(ctx context.Context, f store.QuestionFilter) ([]store.Question, error)
	AddQuestionVote(ctx context.Context, slug, voter string, value int) error
	AddQuestionSuggestion(ctx context.Context, text, category, note string) error
}

// voterRe guards the anonymous vote token: a client-generated id (8–64 chars of
// letters, digits and hyphens, e.g. a UUID). It is a dedupe key, not an identity.
var voterRe = regexp.MustCompile(`^[A-Za-z0-9-]{8,64}$`)

// Server holds the router and its dependencies.
type Server struct {
	cat    Catalog
	images fs.FS             // <slug>.webp files; nil when images aren't deployed
	emoji  map[string]string // slug -> emoji, served at /api/v1/emoji
	spa    fs.FS             // embedded SPA; nil → API-only (non-API routes 404)
	games  *game.Registry    // live multiplayer game rooms
	Router http.Handler

	// gameOrigins are extra host patterns allowed to open a game WebSocket, on
	// top of the always-permitted same-origin case. See WithGameOrigins.
	gameOrigins []string

	// trustedProxies are the networks whose X-Forwarded-For / X-Real-IP headers
	// we believe. See WithTrustedProxies.
	trustedProxies []*net.IPNet
}

// Option adjusts a Server at construction. Options keep New's signature stable
// as the server grows optional dependencies.
type Option func(*Server)

// WithGameOrigins authorises extra Origin host patterns for the game
// WebSocket (e.g. "127.0.0.1:5173" for the Vite dev proxy, which forwards its
// own Host so the browser's Origin no longer matches). Same-origin requests are
// always allowed, so this only ever widens access — leave it empty in
// production.
func WithGameOrigins(patterns []string) Option {
	return func(s *Server) { s.gameOrigins = patterns }
}

// WithTrustedProxies names the networks whose X-Forwarded-For / X-Real-IP
// headers are believed when deriving the client IP for rate limiting. Only the
// reverse-proxy/WAF host belongs here. With none set, forwarding headers are
// ignored and the real TCP peer is used, so a direct client cannot spoof its IP.
func WithTrustedProxies(nets []*net.IPNet) Option {
	return func(s *Server) { s.trustedProxies = nets }
}

// WithSPA serves the embedded single-page app for all non-API routes. Pass the
// build's filesystem (from the `web` package, compiled with -tags embed); nil
// leaves the API headless, as in dev where Vite serves the UI.
func WithSPA(spa fs.FS) Option {
	return func(s *Server) { s.spa = spa }
}

// New wires the routes and middleware. images is the filesystem of animal images
// (nil → the image route 404s); emoji is the slug→emoji map for /api/v1/emoji.
// Options add the embedded SPA (WithSPA) and extra game WebSocket origins
// (WithGameOrigins).
//
// The returned Server owns a game registry with background goroutines; callers
// that outlive a single request should Close it.
func New(cat Catalog, images fs.FS, emoji map[string]string, opts ...Option) *Server {
	s := &Server{cat: cat, images: images, emoji: emoji, games: game.NewRegistry()}
	for _, opt := range opts {
		opt(s)
	}

	r := chi.NewRouter()
	// NB: not chi's middleware.RealIP — that trusts X-Forwarded-For from ANY
	// peer. s.realIP believes the forwarding headers only from a configured
	// trusted proxy, so a direct client can't spoof its IP to beat the limiter.
	r.Use(middleware.RequestID, s.realIP, middleware.Recoverer)
	r.Use(secureHeaders)

	r.Get("/healthz", s.health)
	r.Route("/api/v1", func(r chi.Router) {
		r.Get("/animals", s.listAnimals)
		r.Get("/animals/{slug}", s.getAnimal)
		r.Get("/animals/{slug}/similar", s.similar)
		r.Get("/similar", s.similarByTraits)
		r.Get("/animals/{slug}/image", s.animalImage)
		r.Get("/traits", s.listTraits)
		r.Get("/emoji", s.emojiMap)
		r.Get("/questions", s.listQuestions)

		// Public write endpoints: rate-limited and strictly validated.
		r.Group(func(r chi.Router) {
			r.Use(newRateLimiter(10, time.Minute).middleware) // 10 writes/min/IP
			r.Post("/suggestions", s.createSuggestion)
			r.Post("/animals/{slug}/reports", s.createReport)
			r.Post("/questions/{slug}/vote", s.voteQuestion)
			r.Post("/question-suggestions", s.createQuestionSuggestion)
		})

		// Multiplayer games. Creating a room allocates a goroutine and a tick
		// loop, so it is rate-limited. The socket is long-lived (that is the
		// point) and carries its own per-frame budget once open, but the UPGRADE
		// handshake still allocates a seat/goroutine, so the handshake rate is
		// capped per IP. The limit is generous: a page reload can fire two
		// connects in quick succession (StrictMode double-mount, a flaky link),
		// and a reconnect storm after a network blip is legitimate.
		r.Route("/games", func(r chi.Router) {
			r.With(newRateLimiter(20, time.Minute).middleware).Post("/rooms", s.createRoom)
			r.With(newRateLimiter(10, time.Minute).middleware).Post("/reports", s.createGameReport)
			r.With(newRateLimiter(60, time.Minute).middleware).Get("/ws", s.gameWS)
		})
	})

	// Serve the embedded SPA for everything that isn't an API/health route.
	// Registered routes above take precedence; this catch-all handles the rest.
	if s.spa != nil {
		r.Handle("/*", spaHandler(s.spa))
	}

	s.Router = r
	return s
}

// Close releases the server's background resources (the game registry's reaper
// and every open room).
func (s *Server) Close() {
	s.games.Close()
}

// --- DTOs (JSON shapes; separate from the domain types) ---------------------

type animalDTO struct {
	Slug        string   `json:"slug"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Traits      []string `json:"traits"`
	Score       float64  `json:"score,omitempty"` // Jaccard 0..1, only on similarity results
}

type animalDetailDTO struct {
	Slug        string    `json:"slug"`
	Name        string    `json:"name"`
	NameIT      string    `json:"nameIt,omitempty"`
	NameEN      string    `json:"nameEn,omitempty"`
	NameNL      string    `json:"nameNl"`
	AltNames    string    `json:"altNames,omitempty"`
	Description string    `json:"description"`
	Traits      []string  `json:"traits"`
	SourceURL   string    `json:"sourceUrl,omitempty"`
	Image       *imageDTO `json:"image,omitempty"`
}

// imageDTO carries the image URL plus the attribution the UI must display.
type imageDTO struct {
	URL     string `json:"url"`
	Author  string `json:"author,omitempty"`
	License string `json:"license,omitempty"`
	Source  string `json:"source,omitempty"`
}

type traitDTO struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Count int    `json:"count"`
}

// --- Handlers ---------------------------------------------------------------

// emojiMap returns the slug -> emoji map the finder cards use.
func (s *Server) emojiMap(w http.ResponseWriter, _ *http.Request) {
	if s.emoji == nil {
		writeJSON(w, http.StatusOK, map[string]string{})
		return
	}
	writeJSON(w, http.StatusOK, s.emoji)
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

func (s *Server) listAnimals(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.Filter{
		Lang:    validLang(q.Get("lang")),
		Query:   q.Get("q"),
		Include: splitCSV(q.Get("include")),
		Exclude: splitCSV(q.Get("exclude")),
	}

	animals, err := s.cat.ListAnimals(r.Context(), f)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not list animals")
		return
	}

	out := make([]animalDTO, 0, len(animals))
	for _, a := range animals {
		out = append(out, animalDTO{Slug: a.Slug, Name: a.Name, Description: a.Description, Traits: a.Traits, Score: a.Score})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) getAnimal(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	lang := validLang(r.URL.Query().Get("lang"))

	d, err := s.cat.GetAnimal(r.Context(), slug, lang)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "animal not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not load animal")
		return
	}

	dto := animalDetailDTO{
		Slug:        d.Slug,
		Name:        d.Name,
		NameIT:      d.NameIT,
		NameEN:      d.NameEN,
		NameNL:      d.NameNL,
		AltNames:    d.AltNames,
		Description: d.Description,
		Traits:      d.Traits,
		SourceURL:   d.SourceURL,
	}
	if d.ImagePath != "" {
		dto.Image = &imageDTO{
			URL:     "/api/v1/animals/" + d.Slug + "/image",
			Author:  d.ImageAuthor,
			License: d.ImageLicense,
			Source:  d.ImageSource,
		}
	}
	writeJSON(w, http.StatusOK, dto)
}

// animalImage streams <slug>.webp from the images FS, or 404 if absent.
func (s *Server) animalImage(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	if s.images == nil || !slugRe.MatchString(slug) {
		writeErr(w, http.StatusNotFound, "no image")
		return
	}
	name := slug + ".webp"
	if _, err := fs.Stat(s.images, name); err != nil {
		writeErr(w, http.StatusNotFound, "no image")
		return
	}
	w.Header().Set("Content-Type", "image/webp")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	http.ServeFileFS(w, r, s.images, name)
}

func (s *Server) similar(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	lang := validLang(r.URL.Query().Get("lang"))
	limit := 10
	if n, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && n > 0 && n <= 50 {
		limit = n
	}

	animals, err := s.cat.Similar(r.Context(), slug, lang, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not compute similar animals")
		return
	}

	out := make([]animalDTO, 0, len(animals))
	for _, a := range animals {
		out = append(out, animalDTO{Slug: a.Slug, Name: a.Name, Description: a.Description, Traits: a.Traits, Score: a.Score})
	}
	writeJSON(w, http.StatusOK, out)
}

// similarByTraits ranks animals by Jaccard overlap with the selected trait
// profile (Similarity mode). Reuses the include/exclude query params.
func (s *Server) similarByTraits(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	lang := validLang(q.Get("lang"))
	include := splitCSV(q.Get("include"))
	exclude := splitCSV(q.Get("exclude"))
	limit := 60
	if n, err := strconv.Atoi(q.Get("limit")); err == nil && n > 0 && n <= 500 {
		limit = n
	}

	animals, err := s.cat.SimilarByTraits(r.Context(), include, exclude, lang, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not compute similar animals")
		return
	}
	out := make([]animalDTO, 0, len(animals))
	for _, a := range animals {
		out = append(out, animalDTO{Slug: a.Slug, Name: a.Name, Description: a.Description, Traits: a.Traits, Score: a.Score})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) listTraits(w http.ResponseWriter, r *http.Request) {
	lang := validLang(r.URL.Query().Get("lang"))

	traits, err := s.cat.ListTraits(r.Context(), lang)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not list traits")
		return
	}

	out := make([]traitDTO, 0, len(traits))
	for _, t := range traits {
		out = append(out, traitDTO{Key: t.Key, Label: t.Label, Count: t.Count})
	}
	writeJSON(w, http.StatusOK, out)
}

// --- write handlers (community feedback) ------------------------------------

type suggestionReq struct {
	Name string `json:"name"`
	Note string `json:"note"`
}

type reportReq struct {
	Reason string `json:"reason"`
	Note   string `json:"note"`
}

// createSuggestion accepts a new-animal suggestion. Deduped + counted in the
// store; always answers "received" so repeat/duplicate state isn't enumerable.
func (s *Server) createSuggestion(w http.ResponseWriter, r *http.Request) {
	var req suggestionReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	name, ok := cleanName(req.Name)
	if !ok {
		writeErr(w, http.StatusBadRequest, "name must be 1–60 letters (spaces, - ' . ( ) allowed)")
		return
	}
	note, ok := cleanNote(req.Note)
	if !ok {
		writeErr(w, http.StatusBadRequest, "note too long or contains disallowed characters")
		return
	}
	if err := s.cat.AddSuggestion(r.Context(), name, note); err != nil {
		writeErr(w, http.StatusInternalServerError, "could not save suggestion")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "received"})
}

// createReport accepts a report against an existing animal.
func (s *Server) createReport(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	if !slugRe.MatchString(slug) {
		writeErr(w, http.StatusNotFound, "animal not found")
		return
	}
	var req reportReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if !store.ValidReportReason(req.Reason) {
		writeErr(w, http.StatusBadRequest, "invalid reason")
		return
	}
	note, ok := cleanNote(req.Note)
	if !ok {
		writeErr(w, http.StatusBadRequest, "note too long or contains disallowed characters")
		return
	}
	err := s.cat.AddReport(r.Context(), slug, req.Reason, note)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "animal not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not save report")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "received"})
}

type gameReportReq struct {
	Game   string `json:"game"`
	Reason string `json:"reason"`
	Note   string `json:"note"`
}

// createGameReport accepts a report about a game (bug, rule, unclear, other).
// The game slug is validated against the registry so reports can't be seeded
// for arbitrary strings. Deduped + counted in the store; always "received".
func (s *Server) createGameReport(w http.ResponseWriter, r *http.Request) {
	var req gameReportReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if !game.Exists(req.Game) {
		writeErr(w, http.StatusBadRequest, "unknown game")
		return
	}
	if !store.ValidGameReportReason(req.Reason) {
		writeErr(w, http.StatusBadRequest, "invalid reason")
		return
	}
	note, ok := cleanNote(req.Note)
	if !ok {
		writeErr(w, http.StatusBadRequest, "note too long or contains disallowed characters")
		return
	}
	if err := s.cat.AddGameReport(r.Context(), req.Game, req.Reason, note); err != nil {
		writeErr(w, http.StatusInternalServerError, "could not save report")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "received"})
}

// --- Questions game ---------------------------------------------------------

type questionDTO struct {
	Slug     string `json:"slug"`
	Category string `json:"category"`
	Depth    string `json:"depth"`
	Text     string `json:"text"` // in the requested language, falling back to English
}

// listQuestions returns the active catalogue, optionally filtered by category
// and depth, with the text resolved to the requested language (English fallback
// when a translation is not filled in yet).
func (s *Server) listQuestions(w http.ResponseWriter, r *http.Request) {
	lang := validLang(r.URL.Query().Get("lang"))
	f := store.QuestionFilter{
		Category: r.URL.Query().Get("category"),
		Depth:    r.URL.Query().Get("depth"),
		Status:   "active",
	}
	if f.Category != "" && !store.ValidQuestionCategory(f.Category) {
		writeErr(w, http.StatusBadRequest, "invalid category")
		return
	}
	if f.Depth != "" && !store.ValidQuestionDepth(f.Depth) {
		writeErr(w, http.StatusBadRequest, "invalid depth")
		return
	}
	qs, err := s.cat.ListQuestions(r.Context(), f)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not list questions")
		return
	}
	out := make([]questionDTO, 0, len(qs))
	for _, q := range qs {
		out = append(out, questionDTO{Slug: q.Slug, Category: q.Category, Depth: q.Depth, Text: questionText(q, lang)})
	}
	writeJSON(w, http.StatusOK, out)
}

// questionText picks the text for lang, falling back to English, then to any
// non-empty translation, so a half-translated catalogue never serves "".
func questionText(q store.Question, lang string) string {
	byLang := map[string]string{"en": q.TextEN, "it": q.TextIT, "nl": q.TextNL}
	if t := byLang[lang]; t != "" {
		return t
	}
	if q.TextEN != "" {
		return q.TextEN
	}
	for _, t := range byLang {
		if t != "" {
			return t
		}
	}
	return ""
}

type voteReq struct {
	Value string `json:"value"` // "like" | "dislike"
	Voter string `json:"voter"` // anonymous per-browser token
}

// voteQuestion records a like/dislike for a question. The vote is a signal, not
// a score: it dedupes per (question, voter token) so a re-vote overwrites.
func (s *Server) voteQuestion(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	if !slugRe.MatchString(slug) {
		writeErr(w, http.StatusNotFound, "question not found")
		return
	}
	var req voteReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	value, ok := store.VoteValue(req.Value)
	if !ok {
		writeErr(w, http.StatusBadRequest, "value must be like or dislike")
		return
	}
	if !voterRe.MatchString(req.Voter) {
		writeErr(w, http.StatusBadRequest, "invalid voter token")
		return
	}
	err := s.cat.AddQuestionVote(r.Context(), slug, req.Voter, value)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "question not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not save vote")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "received"})
}

type questionSuggestionReq struct {
	Text     string `json:"text"`
	Category string `json:"category"`
	Note     string `json:"note"`
}

// createQuestionSuggestion accepts a "suggest a question" submission. Deduped +
// counted in the store; always answers "received".
func (s *Server) createQuestionSuggestion(w http.ResponseWriter, r *http.Request) {
	var req questionSuggestionReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	text, ok := cleanQuestionText(req.Text)
	if !ok {
		writeErr(w, http.StatusBadRequest, "question must be 5–200 characters without angle brackets")
		return
	}
	if req.Category != "" && !store.ValidQuestionCategory(req.Category) {
		writeErr(w, http.StatusBadRequest, "invalid category")
		return
	}
	note, ok := cleanNote(req.Note)
	if !ok {
		writeErr(w, http.StatusBadRequest, "note too long or contains disallowed characters")
		return
	}
	if err := s.cat.AddQuestionSuggestion(r.Context(), text, req.Category, note); err != nil {
		writeErr(w, http.StatusInternalServerError, "could not save suggestion")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "received"})
}

// cleanQuestionText validates a suggested question: 5–200 runes, no control
// characters and no angle brackets (defence in depth against stored markup).
func cleanQuestionText(s string) (string, bool) {
	s = strings.TrimSpace(s)
	n := utf8.RuneCountInString(s)
	if n < 5 || n > 200 {
		return "", false
	}
	for _, r := range s {
		if unicode.IsControl(r) || r == '<' || r == '>' {
			return "", false
		}
	}
	return s, true
}

// spaHandler serves the embedded single-page app. It returns the requested
// static file when it exists, and otherwise falls back to index.html so the
// client-side router can handle the path (deep links, refresh). fs.FS rejects
// path traversal, so untrusted URL paths are safe.
func spaHandler(dist fs.FS) http.Handler {
	fileServer := http.FileServer(http.FS(dist))
	index, _ := fs.ReadFile(dist, "index.html")
	serveIndex := func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		// Document-scoped CSP for the embedded SPA, overriding the API-wide policy
		// set by secureHeaders. This is the PRODUCTION build: hashed JS/CSS served
		// from this same origin, so script-src can be locked to 'self' (index.html
		// has no inline <script>). Dev runs a separate Vite server on :5173 that
		// never reaches this handler, so the strict policy does not hamper dev.
		// Fonts come from Google Fonts (the only cross-origin load), hence the
		// googleapis/gstatic allowances; the game WebSocket is same-origin, covered
		// by connect-src 'self' plus ws:/wss:. 'unsafe-inline' is needed for
		// style-src only (the bundler injects a style element at runtime); scripts
		// stay strict.
		w.Header().Set("Content-Security-Policy",
			"default-src 'self'; "+
				"script-src 'self'; "+
				"style-src 'self' 'unsafe-inline' https://fonts.googleapis.com; "+
				"img-src 'self' data:; "+
				"connect-src 'self' ws: wss:; "+
				"font-src 'self' data: https://fonts.gstatic.com; "+
				"object-src 'none'; "+
				"base-uri 'self'; "+
				"frame-ancestors 'none'")
		_, _ = w.Write(index)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if p == "" || p == "." {
			serveIndex(w)
			return
		}
		if f, err := dist.Open(p); err == nil {
			_ = f.Close()
			fileServer.ServeHTTP(w, r) // real asset (hashed JS/CSS, favicon, …)
			return
		}
		serveIndex(w) // unknown path → SPA route
	})
}

// --- middleware -------------------------------------------------------------

// rateLimiter is a tiny fixed-window per-IP limiter for the write endpoints,
// so a single client can't flood the suggestion/report tables. In-memory and
// best-effort (resets on restart); the WAF in front handles broader abuse.
type rateLimiter struct {
	mu     sync.Mutex
	hits   map[string]*window
	limit  int
	window time.Duration
}

type window struct {
	count int
	reset time.Time
}

func newRateLimiter(limit int, w time.Duration) *rateLimiter {
	return &rateLimiter{hits: make(map[string]*window), limit: limit, window: w}
}

func (rl *rateLimiter) allow(ip string, now time.Time) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	w, ok := rl.hits[ip]
	if !ok || now.After(w.reset) {
		rl.hits[ip] = &window{count: 1, reset: now.Add(rl.window)}
		// Opportunistic cleanup so the map can't grow unbounded.
		if len(rl.hits) > 10000 {
			for k, v := range rl.hits {
				if now.After(v.reset) {
					delete(rl.hits, k)
				}
			}
		}
		return true
	}
	if w.count >= rl.limit {
		return false
	}
	w.count++
	return true
}

// realIP overwrites r.RemoteAddr with the forwarded client IP ONLY when the
// direct TCP peer is a trusted proxy; otherwise it leaves the real peer in
// place. X-Real-IP (set by the proxy to the peer it saw) is preferred over the
// leftmost X-Forwarded-For hop (which the client can prepend). With no trusted
// proxies configured, forwarding headers are never honoured, so a direct client
// cannot spoof its IP to defeat the rate limiter.
func (s *Server) realIP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer := r.RemoteAddr
		if host, _, err := net.SplitHostPort(peer); err == nil {
			peer = host
		}
		if ip := net.ParseIP(peer); ip != nil && s.isTrustedProxy(ip) {
			if client := s.forwardedClientIP(r); client != "" {
				r.RemoteAddr = client
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) isTrustedProxy(ip net.IP) bool {
	for _, n := range s.trustedProxies {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// forwardedClientIP reads the client IP a trusted proxy reported, or "" if none.
// It is only ever called when the direct peer is itself a trusted proxy (see
// realIP), so the headers come from our edge, not straight from a client.
//
// X-Real-IP is the single address our edge saw and is preferred. X-Forwarded-For
// is "client, proxy1, proxy2, …" where each hop is APPENDED by the next proxy, so
// a direct client can PREPEND fake left-most entries: the left-most value is
// attacker-controlled and must not be trusted. Instead walk from the RIGHT (the
// hop closest to us) and skip entries that are themselves trusted proxies; the
// first remaining hop is the real client as observed by our trusted edge.
func (s *Server) forwardedClientIP(r *http.Request) string {
	if xr := strings.TrimSpace(r.Header.Get("X-Real-IP")); xr != "" {
		return xr
	}
	xff := r.Header.Get("X-Forwarded-For")
	if xff == "" {
		return ""
	}
	parts := strings.Split(xff, ",")
	for i := len(parts) - 1; i >= 0; i-- {
		hop := strings.TrimSpace(parts[i])
		ip := net.ParseIP(hop)
		if ip == nil {
			continue // malformed hop, skip
		}
		if s.isTrustedProxy(ip) {
			continue // a proxy in the chain, not the originating client
		}
		return hop
	}
	return ""
}

// clientIP is the trusted client IP (host, no port) that Server.realIP left in
// r.RemoteAddr. Shared by the rate limiter and the per-IP room cap so both key
// off the same identity.
func clientIP(r *http.Request) string {
	ip := r.RemoteAddr
	if host, _, err := net.SplitHostPort(ip); err == nil {
		ip = host
	}
	return ip
}

func (rl *rateLimiter) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// r.RemoteAddr is the trusted client IP (see Server.realIP).
		if !rl.allow(clientIP(r), time.Now()) {
			writeErr(w, http.StatusTooManyRequests, "slow down — too many submissions")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// secureHeaders sets conservative response headers. The API is JSON + images
// and (later) the embedded SPA, so framing is denied and MIME sniffing is off.
func secureHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		// Conservative CSP for the API (JSON + images, fetched by the SPA). It
		// blocks framing and <base> hijacking without constraining resource loads;
		// a document-scoped policy (script-src 'self', …) comes with the SPA embed.
		h.Set("Content-Security-Policy", "frame-ancestors 'none'; base-uri 'none'")
		next.ServeHTTP(w, r)
	})
}

// --- helpers ----------------------------------------------------------------

// validLang clamps the lang param to a supported language, defaulting to it.
func validLang(q string) string {
	switch q {
	case "it", "en", "nl":
		return q
	default:
		return "it"
	}
}

// decodeJSON reads a small JSON body (max 4 KiB) into dst, rejecting unknown
// fields and trailing garbage. Bounds the body so a write endpoint can't be
// used to exhaust memory.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return errors.New("invalid JSON body")
	}
	if dec.More() {
		return errors.New("unexpected trailing data")
	}
	return nil
}

// cleanName validates a submitted animal name: 1–60 runes of letters/marks plus
// a small punctuation set. Returns the trimmed name and whether it's valid.
// Rejects digits, angle brackets and control characters outright.
func cleanName(s string) (string, bool) {
	s = strings.TrimSpace(s)
	n := utf8.RuneCountInString(s)
	if n < 1 || n > 60 {
		return "", false
	}
	for _, r := range s {
		switch {
		case unicode.IsLetter(r), unicode.IsMark(r), r == ' ':
		case r == '-' || r == '\'' || r == '’' || r == '.' || r == '(' || r == ')':
		default:
			return "", false
		}
	}
	return s, true
}

// cleanNote validates an optional free-text note: up to 280 runes, no control
// characters and no angle brackets (defence in depth against stored markup).
func cleanNote(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > 280 {
		return "", false
	}
	for _, r := range s {
		if unicode.IsControl(r) || r == '<' || r == '>' {
			return "", false
		}
	}
	return s, true
}

// splitCSV splits a comma list into trimmed, non-empty values (nil when empty).
func splitCSV(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	var out []string
	for _, part := range strings.Split(s, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
