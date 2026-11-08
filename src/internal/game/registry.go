package game

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

const (
	// CodeLen is the length of a room code.
	CodeLen = 4

	// codeAlphabet omits look-alike glyphs (0/O, 1/I) because these codes get
	// read out loud across a room. 32 symbols divide 256 evenly, so drawing
	// bytes modulo the alphabet introduces no bias.
	codeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

	maxRooms = 200

	// maxRoomsPerIP caps how many rooms one client may hold open at once. The
	// global maxRooms alone lets a single IP (or two) grab the whole pool and
	// lock everyone else out, since creation is cheap and rooms live until they
	// idle out; this bounds any one client's share of the pool.
	maxRoomsPerIP = 10

	reapInterval = 30 * time.Second
)

// roomIdleTimeout is how long an empty room is kept before the reaper closes it. Default
// 5 minutes; overridden by TOTEM_ROOM_IDLE_TIMEOUT via SetRoomIdleTimeout. (A room emptied
// by a deliberate leave is deleted at once instead, see Room.Leave.)
var roomIdleTimeout = 5 * time.Minute

// SetRoomIdleTimeout overrides how long an empty room is kept. A non-positive value is
// ignored, keeping the default.
func SetRoomIdleTimeout(d time.Duration) {
	if d > 0 {
		roomIdleTimeout = d
	}
}

// ErrTooManyRooms is returned when the registry is at global capacity.
var ErrTooManyRooms = errors.New("too many open rooms")

// ErrTooManyRoomsForIP is returned when one client already holds maxRoomsPerIP
// rooms open. Distinct from ErrTooManyRooms so the caller can tell the client
// "you have too many open" (a 429) apart from "the server is full" (a 503).
var ErrTooManyRoomsForIP = errors.New("too many open rooms for this client")

// Registry maps room codes to live rooms and reaps the ones nobody is in.
type Registry struct {
	mu    sync.Mutex
	rooms map[string]*Room
	owner map[string]string // room code -> creator IP (absent for unknown-IP creators)
	perIP map[string]int    // creator IP -> number of rooms it currently holds

	stop     chan struct{}
	stopOnce sync.Once
}

// NewRegistry starts a registry and its reaper. Call Close to shut it down.
func NewRegistry() *Registry {
	reg := &Registry{
		rooms: map[string]*Room{},
		owner: map[string]string{},
		perIP: map[string]int{},
		stop:  make(chan struct{}),
	}
	go reg.reap()
	return reg
}

// Create opens a room running the named game with a fresh code. ownerIP is the
// creating client's IP (as the rate limiter sees it); it is used only to enforce
// the per-IP room cap and may be "" when no trusted client IP is known (then the
// room is not counted against any bucket). It errors if the game slug is unknown,
// the registry is at global capacity (ErrTooManyRooms), or this client already
// holds maxRoomsPerIP rooms (ErrTooManyRoomsForIP).
func (reg *Registry) Create(gameSlug, ownerIP string) (*Room, error) {
	reg.mu.Lock()
	defer reg.mu.Unlock()

	if _, ok := gameFactories[gameSlug]; !ok {
		return nil, fmt.Errorf("unknown game %q", gameSlug)
	}
	if len(reg.rooms) >= maxRooms {
		return nil, ErrTooManyRooms
	}
	if ownerIP != "" && reg.perIP[ownerIP] >= maxRoomsPerIP {
		return nil, ErrTooManyRoomsForIP
	}
	// Codes are random, not sequential, so a collision just means drawing again.
	for attempt := 0; attempt < 20; attempt++ {
		code := newCode()
		if _, taken := reg.rooms[code]; taken {
			continue
		}
		r, err := newRoom(code, gameSlug, randUint64(), func() { reg.delete(code) })
		if err != nil {
			return nil, err
		}
		reg.rooms[code] = r
		if ownerIP != "" {
			reg.owner[code] = ownerIP
			reg.perIP[ownerIP]++
		}
		return r, nil
	}
	return nil, ErrTooManyRooms
}

// releaseOwner drops a room's contribution to its creator's per-IP count. The
// caller must hold reg.mu. A no-op for a room with no recorded owner.
func (reg *Registry) releaseOwner(code string) {
	ip, ok := reg.owner[code]
	if !ok {
		return
	}
	delete(reg.owner, code)
	if reg.perIP[ip] <= 1 {
		delete(reg.perIP, ip)
	} else {
		reg.perIP[ip]--
	}
}

// delete removes a room from the registry and closes it. Called when a room empties via a
// deliberate leave (the room invokes its remove hook), and idempotent with the reaper: if
// the sweep already removed the code, this is a no-op.
func (reg *Registry) delete(code string) {
	reg.mu.Lock()
	r, ok := reg.rooms[code]
	if ok {
		delete(reg.rooms, code)
		reg.releaseOwner(code)
	}
	reg.mu.Unlock()
	if ok {
		vlog.Info("room deleted", "event", "room_deleted", "room", code, "reason", "emptied by a deliberate leave")
		r.close()
	}
}

// Get looks up a room by code.
func (reg *Registry) Get(code string) (*Room, bool) {
	reg.mu.Lock()
	defer reg.mu.Unlock()
	r, ok := reg.rooms[code]
	return r, ok
}

// Close stops the reaper and every open room.
func (reg *Registry) Close() {
	reg.stopOnce.Do(func() { close(reg.stop) })
	reg.mu.Lock()
	defer reg.mu.Unlock()
	for code, r := range reg.rooms {
		r.close()
		delete(reg.rooms, code)
	}
}

// NormalizeCode canonicalises a user-typed code.
func NormalizeCode(s string) string {
	return strings.ToUpper(strings.TrimSpace(s))
}

func (reg *Registry) reap() {
	t := time.NewTicker(reapInterval)
	defer t.Stop()
	for {
		select {
		case <-reg.stop:
			return
		case now := <-t.C:
			reg.sweep(now)
		}
	}
}

func (reg *Registry) sweep(now time.Time) {
	// Snapshot under the lock, then query rooms without it: idleSince waits on
	// each room's own goroutine, and holding the registry lock across that
	// would let one wedged room stall every join in the process.
	reg.mu.Lock()
	rooms := make(map[string]*Room, len(reg.rooms))
	for code, r := range reg.rooms {
		rooms[code] = r
	}
	reg.mu.Unlock()

	var dead []string
	for code, r := range rooms {
		if idle, empty := r.idleSince(now); empty && idle > roomIdleTimeout {
			vlog.Info("room reaped (idle)", "event", "room_reaped", "room", code, "idle", idle.Round(time.Second).String())
			r.close()
			dead = append(dead, code)
		}
	}
	if len(dead) == 0 {
		return
	}

	reg.mu.Lock()
	for _, code := range dead {
		delete(reg.rooms, code)
		reg.releaseOwner(code)
	}
	reg.mu.Unlock()
}

// newCode draws a room code from a cryptographic source: codes are the only
// thing guarding a room, so they must not be guessable or enumerable.
func newCode() string {
	b := make([]byte, CodeLen)
	mustRandom(b)
	out := make([]byte, CodeLen)
	for i, v := range b {
		out[i] = codeAlphabet[int(v)%len(codeAlphabet)]
	}
	return string(out)
}

func randUint64() uint64 {
	var b [8]byte
	mustRandom(b[:])
	return binary.LittleEndian.Uint64(b[:])
}

// mustRandom fills b with cryptographic randomness. crypto/rand.Read is
// documented never to fail, so there is no fallback to get wrong.
func mustRandom(b []byte) {
	if _, err := rand.Read(b); err != nil {
		panic("game: crypto/rand failed: " + err.Error())
	}
}
