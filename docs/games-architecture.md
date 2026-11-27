---
link: https://github.com/Niklasvdm/TotemAppIT
version: 0.33.0
relate to:
  - "[[TotemApp-IT]]"
  - "[[TotemApp-IT-Hopper]]"
modified: 2026-11-08T18:00:00
---

```table-of-contents
```

# Multiplayer games — engine architecture

How the realtime multiplayer layer is put together, how **many rooms run side by side in one process**, and how a **new game** plugs into it. The main [README](../README.md#games-multiplayer) covers Bomberman's netcode (prediction, interpolation) in depth; this document is about the **shared engine** underneath it, the per-room isolation model, and the per-game rules that every game adds.

As of **0.34.0** there are **fifteen** games on this engine (plus the Totem Crawler): Bomberman, Codenames, The Mind, The Game, Wavelength, Just One, Love Letter, Decrypto, Hanabi, Skyjo, Questions, Hopper, Shithead, Durak and Perevodnoy. Durak (plain *podkidnoy*) and Perevodnoy (the transfer variant) are the same engine behind two slugs, differing only in whether the perevodnoy transfer is enabled. The full [game catalog](#game-catalog) documents each one. **Bomberman is the only server-authoritative realtime game** (`TickHz 60`); every other game is event-driven on the server. Hopper is realtime on screen, but its simulation runs client-side (its server is an event-driven scoreboard), so only Bomberman streams a server-driven clock.

## UML notation in this document

Every diagram here is **PlantUML**, rendered inline by Obsidian (and by any PlantUML viewer or the server at plantuml.com). Three diagram kinds are used:

| Diagram | PlantUML form | What it shows here |
| --- | --- | --- |
| **Class diagram** | `interface` / `class`, `..|>` realises, `*--` composition, `o--` aggregation, `..>` dependency | the Go types in `internal/game` and how they relate |
| **Activity diagram** | `start` / `repeat` / `if`, `stop` | the room goroutine's single-owner loop |
| **Sequence diagram** | `actor` / `participant`, `->` call, `-->` reply, `-x` drop | the join handshake, play loop and reconnect over the WebSocket |
| **Component diagram** | `[component]`, `-->` wiring | multi-tenancy (one registry, many isolated rooms) and the client transport |

Relationship arrows read: `A ..|> B` "A implements interface B", `A *-- B` "A owns a B (composition)", `A o-- B` "A holds Bs (aggregation)", `A ..> B` "A depends on / uses B". Stereotypes in guillemets (`<<one goroutine>>`) are notes, not code.

## The idea: one engine, many games

Everything that is *not* a game's rules is shared. A room is a code, a set of seats, reconnect tokens, a per-client send queue, an origin-checked WebSocket and a single goroutine that owns the state. Only the rules differ between games, so those live behind one `Game` interface and the engine drives them. A game is registered by slug in `gameFactories` (`engine.go`); `POST /games/rooms?game=slug` is all it takes to open a room running it.

The one capability these games need that Bomberman alone never did is **per-seat private views**: the Codenames spymaster sees the colour key and the guessers do not; in Love Letter you see your own hand and no one else's; in Hanabi it is inverted, you see everyone's hand *except* your own. So the room does not simply broadcast one state to all. On every change a turn-based game renders the view *each seat is allowed to see* and sends each seat its own frame.

Two engine modes cover all fifteen games (the fourteen above plus the Totem Crawler):

- **Realtime** (`TickHz() > 0`): a server clock advances the simulation and broadcasts snapshots. **Bomberman only** (60 Hz). It uses `Outbox.Broadcast` because every player sees the same arena.
- **Event-driven** (`TickHz() == 0`): no game clock. The room only pushes when a command changed something, so an idle room sends nothing. **Every other game.** These use `Outbox.Send` per seat for private views.

## Package & type structure (Go)

```plantuml
@startuml engine-classes
title Game engine — types (internal/game)
skinparam shadowing false
skinparam backgroundColor #FFFFFF
skinparam monochrome true
skinparam defaultFontColor #111111
skinparam classAttributeIconSize 0
hide empty members

interface Game {
  +AddPlayer(name, meta) : (seat, ok)
  +RemovePlayer(seat)
  +Roster() : []RosterEntry
  +WelcomeExtra() : WelcomeExtra
  +Joined(seat)
  +Command(seat, isHost, raw)
  +Dropped(seat)
  +ToLobby()
  +TickHz() : int
  +Tick(now)
}

interface Outbox {
  +Send(seat, v)   : per-seat PRIVATE view
  +Broadcast(v)
  +BroadcastRoster()
  +Seats() : []int
  +Host() : int
}

class Registry {
  -rooms : map[string]*Room  (cap 200)
  -gameFactories : map[slug]constructor
  +Create(game string) : (*Room, error)
  +Get(code string) : (*Room, bool)
  +Close()
  -reap()
}

class Room {
  -code : string
  -game : Game
  -conns : map[int]*Conn
  -held : map[int]heldSeat
  -host : int
  -acts : chan func()
  +Join(name, meta, resume) : (*Conn, WelcomeMsg, error)
  +Command(seat, typ, data)
  +Leave(seat) / Quit(seat) / Begin(seat)
  -run() / step() / broadcastViews()
}

class Conn {
  -seat : int
  -token : string  (128-bit resume)
  -send : chan []byte  (drop-oldest)
  +Out() : <-chan []byte
}

class heldSeat {
  -token : string
  -until : time.Time  (now + reconnectGrace, 2 min)
}

class bombermanGame <<realtime 60Hz>> {
  Broadcasts one shared snapshot
}
class codenamesGame <<event-driven>>
class theMindGame <<event-driven>>
class theGameGame <<event-driven>>
class wavelengthGame <<event-driven>>
class justOneGame <<event-driven>>
class loveLetterGame <<event-driven>>
class decryptoGame <<event-driven>>
class hanabiGame <<event-driven>>

Registry "1" o-- "0..*" Room
Room "1" o-- "0..*" Conn
Room "1" *-- "1" Game
Room ..|> Outbox
Game ..> Outbox : emits through
Room ..> heldSeat
Game <|.. bombermanGame
Game <|.. codenamesGame
Game <|.. theMindGame
Game <|.. theGameGame
Game <|.. wavelengthGame
Game <|.. justOneGame
Game <|.. loveLetterGame
Game <|.. decryptoGame
Game <|.. hanabiGame
@enduml
```

**What each part owns**

| Part | Responsibility | Game-specific? |
| --- | --- | --- |
| `Registry` | room codes (crypto/rand, unguessable), the `gameFactories` slug table, capacity cap, idle reaping | no |
| `Room` | the single-goroutine loop, seats, reconnect/resume tokens, host, send queues, driving the `Game` | no |
| `Conn` | one client's seat, 128-bit resume token, and bounded drop-oldest send channel | no |
| `Game` | the rules: seating, commands, **per-seat view**, optional clock | **yes** |

`Registry`, `Room` and `Conn` are entirely game-agnostic. Bomberman's old `*Match` was lifted out of `Room` and behind `Game` in the 0.3.9 engine refactor, so `bombermanGame` is simply the first (and now only) server-side realtime implementation, wire protocol byte-identical to before. Hopper is realtime too, but it moved its simulation to the client (0.30.2), so its `Game` is event-driven like the turn games.

## The `Game` interface

A game emits frames through the `Outbox` the room hands it, rather than returning a view to the room. **The private-view primitive is `Outbox.Send(seat, v)`:** on a change, an event-driven game loops `Outbox.Seats()` and sends each seat the output of its own `viewFor(seat)` helper (what that seat may see), via a small `broadcastViews()` wrapper. Bomberman instead calls `Outbox.Broadcast` with one shared snapshot. Every method below runs on the room goroutine, so a game needs no locks.

| Method | When the room calls it | Notes |
| --- | --- | --- |
| `AddPlayer(name, meta)` | on join (no resume) | `meta` is a free per-game string (totem slug, …); `ok=false` when full |
| `RemovePlayer(seat)` | when a held seat's grace lapses | |
| `Roster()` | the room builds a roster | slow-changing identities; the room folds in host + "gone" |
| `WelcomeExtra()` | on join | game-specific welcome fields (Bomberman: arena, fuse); turn games leave it zero |
| `Joined(seat)` | right after the welcome | push the initial view; event-driven games call `broadcastViews()` so everyone sees the newcomer |
| `Command(seat, isHost, raw)` | on each client frame | the game parses `raw`; `isHost` gates host-only actions like `start` |
| `Dropped(seat)` | socket dropped, seat held | Bomberman freezes that player; turn games re-broadcast views (the roster "gone" flag changes) |
| `ToLobby()` | once nobody is left to return | reset to the waiting state |
| `TickHz()` | at room start | `0` = event-driven (no clock, **every game but Bomberman**); `60` = Bomberman |
| `Tick(now)` | every tick when `TickHz() > 0` | advance the realtime sim; a nop on turn games |

Turn-based games (`TickHz()==0`) never run a game clock: the room only ticks slowly to reap held seats, and a game pushes through the `Outbox` only when a command changed something, so an idle Codenames room sends nothing.

## Per-seat private views (the shared trick)

This is the one mechanism worth understanding before reading any game. The room keeps the authoritative state inside the `Game`; it never serialises that state directly. Instead:

1. Something changes (a command, a join, a drop).
2. The game calls `broadcastViews()`, which loops `Outbox.Seats()`.
3. For each seat it builds `viewFor(seat)`: a struct containing **only what that seat is allowed to know**, and sends it with `Outbox.Send(seat, view)`.

So the secret never leaves the server for a client that is not entitled to it. The hidden thing differs per game (see the [catalog](#game-catalog)): a colour key, a single word, a hand of cards, a dial target, a 3-digit code. The shapes recur:

- **Role-asymmetric** (Codenames, Decrypto, Wavelength): one role or one team sees something the others do not. The spymaster's frame carries the key; a guesser's does not.
- **Own-hand** (Love Letter, The Game, The Mind): you see your own cards, others see only a count.
- **Hidden-from-one** (Just One): everyone sees the word except the guesser.
- **Inverted** (Hanabi): you see every hand **but** your own, plus whatever hints have revealed about yours.

> **The nil-slice gotcha.** A view sent to the client must never contain a nil slice: `encoding/json` serialises `nil` as `null`, and the client then does `.length` or `.map` on it and white-screens. Always build view slices with `append([]T{}, …)` (never `append([]T(nil), …)`), and guard the client side with `?? []`. This bit both card games once (see the 0.3.9 changelog) and the rule now holds for every game.

## Room lifecycle & the per-seat view loop

```plantuml
@startuml room-loop
title Room goroutine — one owner, private views out
skinparam shadowing false
skinparam backgroundColor #FFFFFF
skinparam monochrome true
skinparam defaultFontColor #111111
start
:newRoom(code, game);
repeat
  if (message?) then (Command)
    :game.Command(seat, isHost, raw)\n  emits via Outbox:\n  Send(seat, view) per seat = private,\n  or Broadcast(v);
  elseif (tick, if TickHz>0) then (Tick)
    :game.Tick(now)\n  emits via Outbox  (Bomberman only);
  else (join / leave / reap)
    :seat + resume-token bookkeeping\n(reassign host, hold/release seats);
    :broadcast roster + per-seat views;
  endif
repeat while (room open?) is (yes)
->no;
:close every Conn.send;
stop
@enduml
```

The room goroutine is the **only** thing that touches game state, so the game needs no locks and stays deterministic. Everything a connection goroutine wants to do is posted onto the room's `acts` channel and executed here, in order. A panic in game code is recovered per room (`Room.safely`) and logged, so one buggy game cannot take down the process or any other room.

## Multi-tenancy & isolation

One `totemd` process hosts **many independent rooms at once**, each potentially a different game, with no shared mutable state between them. The room code is the tenant key: it is the only thing that routes a client to a room, and the only thing guarding it.

```plantuml
@startuml multitenancy
title Multi-tenancy — one registry, many isolated rooms
skinparam shadowing false
skinparam backgroundColor #FFFFFF
skinparam monochrome true
skinparam defaultFontColor #111111
skinparam componentStyle rectangle

[Registry\n(one per process)\nrooms: code -> *Room (cap 200)\ngameFactories: slug -> constructor\nreaper: every 30s] as Reg

package "Room A4K9 (hanabi)" {
  [goroutine + game state A] as RA
  [Conn A · seat 0] as CA0
  [Conn A · seat 1] as CA1
}
package "Room QT7M (bomberman)" {
  [goroutine + game state B] as RB
  [Conn B · seat 0] as CB0
}

Reg --> RA : owns
Reg --> RB : owns
RA --> CA0
RA --> CA1
RB --> CB0

note bottom of Reg : No state is shared between rooms.\nA command on A4K9 can only ever\ntouch A4K9's goroutine and state.
@enduml
```

**How isolation is enforced**

- **One goroutine per room.** A room owns its `Game` on a single goroutine; all mutation funnels through its `acts` channel. There is no lock and no cross-room pointer, so a command for one room is physically unable to reach another's state. A panic is contained to its room (`Room.safely`).
- **Codes are the tenant key, and unguessable.** A `CodeLen = 4` code is drawn from `crypto/rand` over a 32-symbol alphabet with the look-alike glyphs removed (no `0`/`O`, no `1`/`I`), because it gets read aloud across a field. That is ~1.05 million codes; collisions on `Create` just redraw. Knowing a code is the only way to address a room.
- **Capacity cap, global and per client.** The registry holds at most `maxRooms = 200` rooms; `Create` returns `ErrTooManyRooms` past that. On top of the global cap, one client may hold at most `maxRoomsPerIP = 10` rooms open at once (`Create` returns `ErrTooManyRoomsForIP`, surfaced as a `429`), so a single IP (or two) cannot grab the whole pool and lock everyone else out: the per-minute create limiter only slows a burst, it does not bound how many rooms one client accumulates over time. The count is keyed by the same trusted client IP the rate limiter uses, decremented when a room is deleted or reaped; a creator with no known trusted IP (`""`) is not counted. Opening a room also allocates a goroutine, so creation stays rate-limited per IP at the HTTP layer.
- **Idle reaping.** A background reaper runs every `reapInterval = 30s` and closes any room that has been **empty** longer than `roomIdleTimeout` (default `5m`, set by `TOTEM_ROOM_IDLE_TIMEOUT`), freeing the goroutine and the code. A room with any connected or held seat is never reaped. A room emptied by a **deliberate leave** (a bye, not a dropped socket) skips the wait and is deleted at once (`Room.Leave` calls the registry's remove hook); a drop holds the seat, so the room survives for the reconnect grace.
- **Per-connection limits.** Each socket has a `maxGameFrame = 512`-byte frame cap and a per-second frame budget (`maxClientMsgRate`, 4× the tick rate), and nicknames are validated server-side. A flooding or oversized client is dropped, not trusted.
- **Origin-checked, rate-limited upgrade.** The WebSocket upgrade only accepts an `Origin` whose host matches the `Host` the backend sees (same-origin). `TOTEM_ALLOWED_ORIGINS` widens that for the Vite dev proxy only; it is empty in production. The upgrade handshake is also behind the per-IP fixed-window limiter (60/min, the same limiter as the write endpoints), so a handshake flood or a scripted room-code brute-force is capped before a socket is accepted. A no-`Origin` script bypasses the Origin check but not the limiter.
- **Pumps recover.** The detached `gameWritePump` / `gamePingPump` goroutines (one pair per connection, outside the room goroutine and chi's recoverer) each `recover()` and log, so a panic in a pump closes that one connection instead of crashing the process. The room dispatcher `room.do` carries a 5s watchdog that logs a stuck command: a goroutine cannot be preempted, so a Command/Tick that loops forever cannot be killed, but it is at least made observable.

**The knobs, in one place**

| Constant | Value | Where | Meaning |
| --- | --- | --- | --- |
| `CodeLen` | 4 | `registry.go` | room-code length (32^4 ≈ 1.05M codes) |
| `maxRooms` | 200 | `registry.go` | process-wide room cap |
| `maxRoomsPerIP` | 10 | `registry.go` | per-client concurrent room cap (429 past it) |
| `roomIdleTimeout` | 5 min (default, `TOTEM_ROOM_IDLE_TIMEOUT`) | `registry.go` | how long an empty room is kept before reaping; a deliberate leave deletes an empty room at once |
| `reapInterval` | 30 s | `registry.go` | how often the reaper runs |
| `reconnectGrace` | 2 min | `room.go` | how long a dropped seat is held (generous so a phone reload resumes) |
| resume token | 16 bytes (128-bit) | `room.go` | per-seat reconnect secret, base64url |
| `maxGameFrame` | 512 B | `api/games.go` | inbound frame size cap |
| `maxClientMsgRate` | 4 × TickHz | `api/games.go` | per-second inbound frame budget |
| WS handshake limit | 60/min per IP | `api/api.go` | fixed-window limiter on the `/games/ws` upgrade (shared with the write routes) |
| `room.do` watchdog | 5 s | `game/room.go` | logs a command/tick that has not returned (a wedge cannot be preempted) |

## Networking — handshake, protocol, reconnect

```plantuml
@startuml ws-sequence
title Join a room and play
skinparam shadowing false
skinparam backgroundColor #FFFFFF
skinparam monochrome true
skinparam defaultFontColor #111111
actor Client
participant "api\n(HTTP)" as API
participant "Room\n(goroutine)" as Room
participant "Game" as Game

== create ==
Client -> API : POST /api/v1/games/rooms?game=<slug>
API -> Room : Registry.Create(slug)
API --> Client : 201 { code }

== join (WebSocket) ==
Client -> API : GET /api/v1/games/ws?code&name&animal&resume
note right of API : Origin checked (same-origin\n+ dev allowlist); 512B frame cap;\nper-second frame budget
API -> Room : Join(name, meta, resume)
alt valid resume token (constant-time compare)
  Room -> Game : reclaim held seat
else fresh
  Room -> Game : AddPlayer(name, meta)
end
Room --> Client : welcome { you, host, token, roster, … }
Room -> Game : Joined(you)
Game -> Room : Outbox.Send(you, view)  /  broadcastViews()
Room --> Client : initial private view
Room -> Room : broadcast roster to all

== play ==
loop until bye / drop
  Client -> Room : { t:"<cmd>", … }
  Room -> Game : Command(seat, isHost, raw)
  Game -> Room : Outbox.Send(seat, view) / Broadcast(v)
  Room --> Client : updated (private) view
end

== drop & resume ==
Client -x Room : socket drops
Room -> Room : hold seat for reconnectGrace (2 min)
Client -> API : GET …/ws?resume=<token>
Room --> Client : welcome (same seat, state intact)
@enduml
```

The frames on the wire are the same four for every game: `welcome` (seat, host, resume token, roster, **and the room's `game` slug**), `roster` (identities + host + "gone" flags), `state` (the per-seat view, each game's own shape) and `error`. The handshake, origin check, frame caps and resume-token flow are shared and unchanged from Bomberman. **What a game controls is only the message `t` values it accepts in `Command`, and the shape of the struct `viewFor` returns.**

Three cross-cutting guards live at the room boundary, so no game repeats them:

- **Game-slug check (client).** A room is bound to one game at creation, and the welcome now carries that slug. Each client page compares it to its own and, on a mismatch (a shared or mistyped code for another game), shows a "this is a <Game> room, join it?" notice instead of rendering frames meant for a different UI. The slug is untrusted input: the client only looks it up in a fixed allowlist (`games/WrongGameNotice.tsx`), never building a route from the raw string.
- **Command size cap (server).** `Room.Command` drops any client frame over `maxCommandBytes` (8 KiB) before it reaches game parsing. Commands decode through the shared `decodeCmd[T]` helper (`command.go`), the one place to harden parsing.
- **Identical-frame skip (server).** `sendTo` does not re-send a per-seat view byte-identical to the last one sent to that connection (the UI renders latest state, so it carries nothing). It is reconnect-safe: a reclaimed seat gets a fresh `Conn` and a full frame via `Joined`. Bomberman is unaffected (it broadcasts).
- **Reconnect supersedes the stale connection (server).** A seat is reclaimed by its resume token, but a silently-dropped socket (macOS App Nap, a backgrounded tab, a lid-sleep) can linger seated for up to a ping interval (~25s) before the server notices. A reconnect inside that window used to fail the reclaim and seat the client as a **new** player (in the crawler, a fresh hero on the start tile: a "teleport"). Now `Join` reclaims the live seat on a valid token and **supersedes** the old connection: it closes the old send queue (unwinding its pumps, so it stops issuing commands), and connections carry identity so `Command` ignores a superseded socket's frames and its delayed `Leave`/`Quit` no-ops instead of evicting the connection that replaced it. Trade-off: the token now lets a client take over its seat even while connected (not only after a drop); the token is the single per-seat secret. A **reclaim keeps the client's existing token** (only a *fresh* seat mints a new one): a page reload can fire two connects almost at once (React StrictMode's dev double-mount, or a flaky network), both carrying the same resume token, and if the first reclaim rotated the token the second would no longer match the held seat and would be seated as a **new** player (a duplicate session on a phone reopen). Keeping the token on reclaim means that racing second connect reclaims the same seat (`TestRacingReconnectWithSameTokenReclaims`).
- **Room-gone close code (server + client).** A missing or closed room must be told apart from a flaky connection, or a client would reconnect-spam a room that no longer exists (a phone that re-opens a dead room is the common case). A failed HTTP upgrade cannot carry that distinction: a browser surfaces it as close code 1006, the same as any network drop. So the server **accepts** the socket and then closes with a dedicated application code `wsCloseRoomGone` (`4404`, in the browser-readable 4000-4999 range), both for an unknown code at join (`gameWS`) and for a room that closes mid-session (`gameWritePump`). The shared transport (`useRoom`) treats `4404` as terminal: it stops reconnecting at once, drops the stale resume token, and surfaces "This room is no longer available." Two other application closes round out the join failures: **1008** (`StatusPolicyViolation`) for an invalid player name and **1013** (`StatusTryAgainLater`) for a room that is full / unavailable. Any other close (a plain network drop, which surfaces as `1006`) keeps retrying with **full-jitter exponential backoff** for a **5-minute window** (comfortably longer than the seat-hold grace, so a blip never abandons a live seat), after which the Disconnected screen shows the close reason and a **Reconnect** button.

## Logging & observability

> Status: implemented across the engine. Connection lifecycle + the crawler trace landed with the logging in **0.18.0**, and the per-command debug trace reached **every game in 0.18.1**. It exists because a recent "a hero teleported mid-game" report could not be traced at all.

The aim is enough signal to reconstruct an incident without drowning the journal or the 60 Hz tick loop. Four principles: structured key/value records, one line per meaningful event, strict level discipline, and nothing on the hot path or near a secret.

**Library and the two loggers.** Go's stdlib `log/slog` (no new dependency, keeping with the minimal-imports rule). `config.SetupLogging` builds everything from the environment and returns two loggers over one stderr stream (captured by the journal), differing only in their level floor:
- the **default** logger (`slog.SetDefault`, reached through package-level `slog.Info`/`Debug`/…) is gated at `TOTEM_LOG_LEVEL`, **default `error`**, so the server is quiet by default. General logs and the routine stuff live here.
- the **verbose** logger always emits (floor `debug`), for what we want to see regardless of that quiet default: connection drops and reconnects (every room), and a room's gameplay trace once it is started in debug. The games engine receives it via `game.SetVerboseLogger`; the crawler gates its calls behind the room's debug flag, so only a **debug-activated room** is noisy ("verbose, activated per game"). This is deliberately not level-gated: a drop or reconnect shows even at the `error` default.

The DB key is never passed to either logger (it stays env-only; see the root README security section).

**Levels.**

| Level | Meaning | Examples |
| --- | --- | --- |
| `error` | broke, needs a human | panic recovery, store/migrate/listen failure, a frame that would not marshal |
| `warn` | recoverable anomaly or client misbehaviour | rate-limit trip, oversized or malformed frame, origin rejected, resume with an expired/invalid token, a queue-full dropped frame |
| `info` | lifecycle milestone, low frequency | server up/down, **reconnect**, held-seat expiry, host reassign, game start, crawler level + boss laid, game over |
| `debug` | per-command / per-turn detail, off by default | each command dispatched, crawler dice roll, tile lay, attack resolution, **portal / teleport**, downed / revive, per-seat view send |

Connection **drops** and **supersedes** are logged at `warn`, and drops/reconnects/supersedes go to the always-on **verbose** logger so they surface even at the `error` default. The crawler's per-command / tile-lay / portal trace is `debug` on the verbose logger, gated by the room's debug flag.

**Why only these four.** The broad industry superset is six (`trace` · `debug` · `info` · `warn` · `error` · `fatal`), with syslog adding `notice` / `critical` / `alert` / `emerg` on top. We deliberately take the pragmatic Go set:
- **No `fatal` level.** `fatal` conventionally means "log, then exit the process", and `slog` omits it on purpose: calling `os.Exit` from inside a logging call skips deferred cleanup. Startup failures follow the Go idiom (`main` logs at `error` then `os.Exit(1)` for config / store / migrate / listen), which is the only place an exit belongs.
- **No `notice` / `critical` / `alert` / `emerg`.** These are syslog severities for a multi-service host ("page someone", "system unusable"); for a single game binary `info` and `error` cover the ground.
- **`trace` is reserved, not yet used.** `slog`'s levels are ints spaced four apart on purpose (`Debug=-4, Info=0, Warn=4, Error=8`), so a finer level slots into the gap without a new type: `const LevelTrace = slog.LevelDebug - 4`. If Bomberman's 60 Hz per-tick stream ever needs its own tap (so `debug` can stay per-command), it goes here; until then `debug` is simply gated harder on the hot path.

**Field conventions.** A small, low-cardinality, stable key set, so records grep cleanly and ship as JSON: `event` (a verb), `room` (code), `game` (slug), `seat` (int), `conn` (a short id minted when the socket is accepted, so one connection's whole life traces end to end: accept, join or resume, supersede or leave, close), `close` (the WS close code). The crawler adds, at `debug` only, `level`, `turn`, `cmd`, `boss`. Typical calls:

```go
slog.Info("player joined", "event", "join", "room", r.code, "game", r.slug, "seat", slot, "conn", connID, "resumed", resumed)
slog.Warn("resume rejected", "event", "resume_fail", "room", r.code, "conn", connID, "reason", "expired")
slog.Debug("crawler command", "event", "cmd", "room", r.code, "seat", seat, "cmd", kind) // never above debug: turn games are chatty, Bomberman is 60 Hz
```

**Where it hooks.**

| Event(s) | Source | Logger / level | Status |
| --- | --- | --- | --- |
| `reconnect` (with `superseded`), `supersede`, `drop`, `drop_expired`, `leave` | `room.go` | verbose (info / warn) | wired |
| `join_fail` (4404 / room full), `room_deleted`, `room_reaped` | `api/games.go`, `registry.go` | verbose (info / warn) | wired |
| panic recovery | `room.go` | default, `error` | wired |
| crawler `cmd` (seat/level/turn/step), `lay`, `portal` | `crawler.go` | verbose `debug`, gated by the room's debug flag | wired |
| each other game's `cmd` | each game `*.go` | default `debug` (global level); Bomberman omits per-frame input | wired |
| per-connection `conn` id + close code | `api/games.go` | — | planned |

The verbose (always-on) lines show even at the quiet `error` default; the `cmd`/`lay`/`portal` trace is the end-to-end detail the earlier teleport incident needed.

**Hot-path discipline.** Bomberman ticks 60 times a second, so nothing per-tick goes above `debug`, and even `debug` is guarded (a flag check like the crawler's room-debug gate, or `slog.Default().Enabled`) so no record is built when it would only be discarded. Turn-based games change state rarely, so their per-command lines sit at `debug` and stay silent at the default level.

**Config (env-only, per house rule).** `TOTEM_LOG_LEVEL` (`debug|info|warn|error`, **default `error`**, so the server is quiet unless asked) and `TOTEM_LOG_FORMAT` (`text|json`, default `text`; set `json` in prod for the journal and any shipping). Both read in `internal/config`, which builds the handlers (`config.SetupLogging`).

This is distinct from the **client** debug overlays (Bomberman's `F3`, the crawler's debug HUD): those are per-player, in-browser, and show live view state. Server logs are the operator's view and never reach a client.

**Design Decision / Risk / Mitigation.**
- **Decision:** stdlib `slog`, leveled and structured, env-configured, default `error`; a second always-on "verbose" logger for connection lifecycle and per-debug-room gameplay; `debug` gated off the hot path.
- **Risk:** log volume at 60 Hz; leaking the DB key or player data; per-record cost on the tick loop.
- **Mitigation:** no per-tick logging above `debug`, and `debug` is flag-/`Enabled`-gated; the DB key is never handed to a logger (it stays env-only, see the root README security section); only already client-visible data is logged (nickname, seat, room code), with client IPs at `debug`/`warn` only for abuse triage and only the trusted-proxy-resolved address, never a spoofable header.

## Client structure

Bomberman's client is heavy because it predicts and interpolates at 60 Hz. The turn-based games are the opposite: state changes rarely, so the client just renders whatever the server last sent. The transport is the shared part, and it exists today (it was "planned" when this doc was first written in 0.3.x).

```plantuml
@startuml client-structure
title Web client — shared transport, per-game page
skinparam shadowing false
skinparam backgroundColor #FFFFFF
skinparam monochrome true
skinparam defaultFontColor #111111
skinparam componentStyle rectangle

[useRoom() hook\nconnect · resume · roster · status\n(games/useRoom.ts)] as hook
[game page component\n(render server view + send commands)] as page
[RoomBar · Card · GameRules\n(shared UI pieces)] as ui

[bomberman net.ts\nprediction · interpolation] as bomb <<Bomberman only>>

hook --> page : server view frames (V)
page --> hook : send(command)
ui --> page : code bar, cards, ⓘ rules modal
note bottom of bomb : Bomberman keeps its own\n60Hz prediction layer;\nturn-based games do not\nneed it.
@enduml
```

The shared client pieces, all under `src/web/src/games/`:

- **`useRoom.ts`** — the game-agnostic transport hook, `useRoom<V>(code, name, meta?)`: connect, resume token, roster, reconnect with backoff, and the latest server view typed as `V`. No prediction. Turn-based pages read `g.view`, `g.you`, `g.host`, `g.status` and call `g.send(cmd)`.
- **`RoomBar.tsx`** — the header shared by every turn-based game: room code with a copy button, the game title, the ⓘ rules button, and Leave.
- **`Card.tsx`** — a CSS playing card (no image assets) coloured by its value band, used by The Game and The Mind.
- **`GameRules.tsx` + `rules.ts`** — the ⓘ "how to play" modal and its per-game content (summary, numbered steps, worked example), reachable from the index and in-game.

New game on the client = one entry in the `GAMES` array in `games/GamesPage.tsx`, one route in `App.tsx`, a page component, a `rules.ts` entry, and i18n title/blurb keys. See [Adding a new game](#adding-a-new-game).

## Game catalog

Every game reuses the whole engine; the per-game notes below are **all it adds**. Rules follow the published editions; where a game simplifies the boxed rules for online play it is flagged. "References" are the open-source implementations or rulebooks the rules were lifted from (never invented). Backend file is under `internal/game/`; the client page under `src/web/src/games/`.

### Bomberman — realtime arena
- **Players / type:** 2–4, free-for-all. **Engine:** realtime, `TickHz 60`.
- **Private view:** none; one shared arena snapshot is broadcast. This is the only game that predicts and interpolates client-side.
- **State:** a 15×13 wall/crate grid (seeded), players, bombs, blasts, power-ups.
- **Commands:** `input` (direction + bomb key, sequence-numbered), `start`, `restart`, `bye`.
- **Win:** last player standing takes the round; the host starts the next.
- **Detail:** the whole netcode (server-authoritative sim, prediction, reconciliation, the F3 HUD) is documented in the [README](../README.md#netcode). **File:** `bomberman.go` (+ `arena.go`, `sim.go`, `state.go`). **Client:** `bomberman/` (+ `net.ts`, `render.ts`, `movement.ts`).

### Codenames — two-team word grid (plus Duo)
- **Players / type:** 4–10, two teams; or exactly 2, co-op, in **Duo** mode. **Engine:** event-driven.
- **Private view (role-asymmetric):** both **spymasters** see the 5×5 colour key (which tiles are their agents, the enemy's, bystanders, the assassin); guessers see only revealed tiles. The first to claim spymaster on a team keeps it.
- **State:** 25 words, the colour key, revealed tiles, current clue + count, whose turn, scores.
- **Commands:** `clue(word, count)` (spymaster), `guess(tile)` / `pass` / `confirm` (guessers), `start` / `restart`.
- **Team voting (0.28.1):** a guess is a per-member vote for a tile (or `pass`); tapping a card casts or OKs it, and a tile flips only on an explicit `confirm` once it has a majority of the guessers. The view carries per-tile vote tallies. An in-game team strip shows your team and a 👑 on the active spymaster.
- **Win:** reveal all your team's agents; tap the assassin and you lose instantly.
- **Duo mode (0.33.0):** the host switches the lobby with `mode("teams"|"duo")`; Duo is refused with 3+ players seated and a third join is refused once it is on (`AddPlayer` returns full). Same room, same game slug, rules in `codenames_duo.go`. The key is **double-sided**: each side has 9 agents, 3 assassins and 13 bystanders, laid out per the published Duo card (3 shared agents, 15 distinct). **Private view (per side):** `key` carries only the seat's own side; `partnerKey` is sent only once the game is over. Turns alternate: one side clues (`clue`), the other taps (`guess`, no count+1 limit) and may `pass` after at least one hit. A guess is judged on the clue-giver's side: agent = keep going, bystander = turn ends and the tile is marked for that side (`duoBy`, public), assassin = both lose. If the next clue-giver has no agents left, the same side clues again. Each turn spends one of **9 timer tokens**; at zero the game enters `sudden`: no clues, either player taps what they think is an agent on the partner's side, any miss loses. Win: all 15 agents found.
- **Refs:** [lxu213](https://github.com/lxu213/codenames), [cmkoller](https://github.com/cmkoller/codenames), [koldoon](https://github.com/koldoon/codenames-game). 403-word deck. **Files:** `codenames.go` (7 tests), `codenames_duo.go` (9 tests in `codenames_duo_test.go`). **Client:** `codenames/CodenamesPage.tsx`, `codenames/Duo.tsx`.

### The Mind — co-op nerve
- **Players / type:** 2–4, co-op. **Engine:** event-driven (no clock; timing is human nerve, not a server timer).
- **Private view (own-hand):** you see your own cards; others see only the shared pile and counts.
- **State:** level, lives, stars (shurikens), the ascending shared pile, per-player hands.
- **Commands:** `play` (your lowest card, by feel), `star` (vote a throwing star), `next` (host: start the next round after a clear), `start` / `restart`.
- **Win:** clear the final level (12/10/8 for 2/3/4 players). Playing out of order burns a life and (house rule) **restarts the whole level from a fresh deal**, rather than discarding the lower cards and continuing; the HUD flashes a breaking heart and a "the level restarts" banner. Clearing a level grants milestone **bonus stars** (levels 2,3,5,6,8,9) and **lives** (3,6,9), and the finished board is held until the host presses **Next round**.
- **Refs:** [RafeArnold](https://github.com/RafeArnold/the-mind), [JonSeijo](https://github.com/JonSeijo/the-mind-online), [oraki23](https://github.com/oraki23/TheMindOnline). **File:** `mind.go` (7 tests). **Client:** `themind/MindPage.tsx`.

### The Game — co-op card descent
- **Players / type:** 1–5, co-op. **Engine:** event-driven.
- **Private view (own-hand):** your hand is yours; piles and counts are public.
- **State:** four piles (two up from 1, two down from 100), draw deck, hands (8/7/6 for 1/2/3–5), per-pile history, reserved ("called") piles, whose turn (a random player begins).
- **Commands:** `play(card, pile)` (≥2 per turn, 1 once the deck is empty, with the "exactly 10 back" reverse trick), `reserve(pile)` (✋ flag a pile), `endturn`, `start` / `restart`.
- **Win:** play every card. Lose if a player cannot make their minimum.
- **Ref:** [spiel-des-jahres.de](https://www.spiel-des-jahres.de/en/games/the-game/) / [lschlesinger/the-game](https://github.com/lschlesinger/the-game). **File:** `thegame.go` (6 tests). **Client:** `thegame/TheGamePage.tsx`.

### Wavelength — two-team spectrum
- **Players / type:** 4–12, two teams. **Engine:** event-driven.
- **Private view (role-asymmetric):** only the current **psychic** sees the hidden target zone on the 0–20 dial; their team and the opponents do not.
- **State:** the spectrum concept pair, the hidden target, the dial, the clue, the opponents' left/right bet, scores, teams.
- **Commands:** `clue(text)`, `dial`, `lock`, `bet(left|right)`, `confirm`, `next` / `restart`.
- **Team voting (0.28.0):** the dial stays collaborative, but `lock` and `bet` are per-member toggle votes; the decision resolves by **majority then an explicit `confirm`** (no single player decides for the team). The view carries the ready/bet tallies; an in-game team strip shows your team, teammates and a 👑 on the psychic (the game-master).
- **Win:** first team to 10. Scoring 4/3/2/0 by dial distance, +1 for a correct bet. Needs 2+ per team.
- **Ref:** [cynicaloptimist/longwave](https://github.com/cynicaloptimist/longwave) (MIT), 168-pair deck. **File:** `wavelength.go` (5 tests). **Client:** `wavelength/WavelengthPage.tsx`.

### Just One — co-op one-word clues
- **Players / type:** 3–8, co-op. **Engine:** event-driven.
- **Private view (hidden-from-one):** everyone sees the mystery word **except** the rotating guesser, whose frame omits it until the result.
- **State:** the word, the rotating guesser, each writer's clue, the surviving (non-duplicate) clues, round number, score.
- **Commands:** `start`, `clue(word)` (writers), `guess(word)` / `pass` (guesser), `next` (host), `restart`.
- **Win:** co-op score over 13 rounds. Identical (case-insensitive) clues, and clues equal to the word, cancel out before the guesser sees them.
- **Simplification:** a wrong guess scores nothing (no penalty-card rule). Reuses the Codenames word deck. **File:** `justone.go` (4 tests). **Client:** `justone/JustOnePage.tsx`.

### Love Letter — deduction knockout
- **Players / type:** 2–4, free-for-all. **Engine:** event-driven.
- **Private view (own-hand + targeted reveal):** you see only your own hand; a Priest sends its player a **private** peek at one rival's card.
- **State:** per-player hand (1–2 cards), discards, out/protected flags, tokens, the deck, the set-aside card, the 2-player face-up cards.
- **Commands:** `play(card, target, guess)` (the card's effect decides which of target/guess apply), `next` (host), `restart`.
- **Win:** last player in, or the highest card at a drained deck (discard-sum tiebreak), wins a token; first to 7/5/4 tokens for 2/3/4 players wins. The eight cards: Guard(1) guess, Priest(2) peek, Baron(3) compare, Handmaid(4) protect, Prince(5) force-discard, King(6) swap, Countess(7) forced with royalty, Princess(8) out if discarded.
- **Ref:** standard edition rulebook. **File:** `loveletter.go` (5 tests). **Client:** `loveletter/LoveLetterPage.tsx`.

### Decrypto — two-team code clues
- **Players / type:** 4–8 (two teams of 2+). **Engine:** event-driven.
- **Private view (role-asymmetric):** a team sees only its own four secret words; the 3-digit code is shown only to the round's encryptor until the reveal.
- **State:** each team's four words, the code (distinct digits 1–4), the three clues, both teams' guesses, interception/miscommunication tokens, the public history of past clues, scores.
- **Commands:** `start`, `clue([3])` (encryptor), `decode([3])` / `intercept([3])` (propose a guess), `confirm` (OK the proposal), `next` (host), `restart`.
- **Team voting (0.28.1):** `decode`/`intercept` now **propose** a 3-digit guess; it latches only once a majority of the eligible group `confirm` it (any member can propose a different code instead). The view carries the live proposal + approval count. An in-game team strip shows your team and a 👑 on the encryptor.
- **Win:** intercept the enemy code twice to win; miss your own twice to lose; otherwise most interceptions after 8 rounds.
- **Simplification:** the teams **alternate** as the encrypting team rather than both encrypting every round. Reuses the Codenames word deck. **File:** `decrypto.go` (4 tests). **Client:** `decrypto/DecryptoPage.tsx`.

### Hanabi — co-op inverted-hand fireworks
- **Players / type:** 2–5, co-op. **Engine:** event-driven.
- **Private view (inverted):** you are sent the **faces of everyone else's cards** but only what hints have revealed about your own (both positive "this is red" and negative "these are not 3s" knowledge are tracked).
- **State:** 50-card deck (5 colours × 1,1,1,2,2,3,3,4,4,5), each hand (4–5 cards), five colour stacks, discards, 8 hint tokens, 3 fuses, whose turn, the final-round countdown.
- **Commands:** `hint(target, kind:color|value, value)` (spend a token, marks all matching cards), `discard(card)` (regain a token), `play(card)`, `restart`.
- **Win:** build five stacks 1→5 (perfect 25). A misplay burns a fuse; three blown fuses end the show. Completing a stack returns a hint token; the deck emptying triggers one final turn each. Score is the sum of the stack tops.
- **Ref:** standard edition rulebook. **File:** `hanabi.go` (6 tests). **Client:** `hanabi/HanabiPage.tsx`.

### Skyjo — push-your-luck grids
- **Players / type:** 2–8. **Engine:** event-driven.
- **Mostly public board:** every face-up card is visible to all and every face-down card is hidden from everyone (including its owner), so `viewFor` is the same for all seats except one private field: the card the **active** player has drawn from the deck and is still deciding on is sent only to that seat.
- **State:** 150-card deck (−2 ×5, −1 ×10, 0 ×15, 1–12 ×10 each), each player's 3×4 grid of cells (value / face-up / cleared), the discard pile, the held card + its origin, whose turn, the closing seat and the final-turn countdown, running totals.
- **Flow:** a `setup` phase (everyone flips 2) picks the highest-sum starter, then on a turn you `draw` the deck (then `swap` into a cell, or `discardDraw` and `flip` a face-down one) or `takeDiscard` (then `swap`). Three equal face-up cards in a column clear (score 0).
- **Win:** turning your whole grid up closes the round; everyone else gets one more turn, grids are revealed and summed, and the closer's score doubles if it is positive and not the lowest. First total past 100 ends the game; lowest total wins.
- **Ref:** published edition rules (deck + closer-penalty confirmed against the rulebook). **File:** `skyjo.go` (7 tests). **Client:** `skyjo/SkyjoPage.tsx`.

### Questions — conversation / prompt deck
- **Players / type:** 2+, co-op. **Engine:** event-driven. No winner, no timer.
- **Fully public:** a drawn question is shown to the whole room, so `viewFor` is identical for every seat (no private field at all). The host starts; after that **anyone** can draw the next prompt (co-op, no turns), optionally narrowing the draw by category.
- **No DB handle (the load-bearing constraint):** a `Game` is built with only an `Outbox`, so it cannot read the catalogue or persist a vote. The catalogue lives in the DB (`question`, seeded from `data/questions.json`); `totemd` loads the active rows into a package-level deck at startup (`game.SetQuestionDeck`) and each room draws from a snapshot of it. Likes/dislikes and suggestions therefore travel over HTTP (`POST /api/v1/questions/{slug}/vote`, `/question-suggestions`), not the socket; the room's report flag is the shared one.
- **State:** a snapshot deck of `QuestionCard`s, the current category filter, the current card index, a per-session `seen` set for no-repeat (reshuffles the filtered pool once exhausted), and a drawn counter.
- **Categories:** eleven, in three client groups: six **personal** piles (icebreaker, getting-to-know-you, deep, relationship, know-yourself, playful), four **topic** piles (science-tech, society-history, culture, big-questions), and one **18+** pile (`intimate`, original authored content). Categories are validated in `store.ValidQuestionCategory`, not a DB CHECK (migration `0006` relaxed it).
- **18+ is opt-out:** adult prompts show by default; the draw command carries a `sfw` flag (the drawer's "SFW only" toggle) that excludes adult categories from a random draw and refuses an adult-pile draw. No age gate, by design.
- **Flow:** `start` (host) → lobby to play with no card (the table clicks a pile); `draw {category?, sfw?}` (any seat) → next; `reset` (host) → lobby.
- **Ref:** SFW prompts curated from CC BY `jackships/conversation-topics`; the 18+ set authored originally. **File:** `questions.go` (7 tests). **Client:** `questions/QuestionsPage.tsx`. **Feedback DB:** migrations `0005_questions.sql` / `0006_question_categories.sql`; review via `totem-admin question-suggestions` / `low-rated-questions`.

### Hopper — road-and-river crossing (client-side sim)
- **Players / type:** 1-8 race. Realtime on screen, but the simulation runs **in the browser**, not on the server (reworked in 0.30.2 to kill input lag over the WAF).
- **Why client-side (the key pattern):** each player crosses their own board, boards never interact, and obstacles are a pure, periodic function of (level, time) (`obstacleAt(l, t, cx)` in `hopper/levels.ts`). With nothing shared and nothing random, there is no reason to round-trip hops: the client owns the whole sim (`hopper/sim.ts`), so hops, traffic, logs, collisions, the per-life timer and lives all resolve locally at the display refresh rate.
- **Server = lobby + scoreboard:** `hopperGame` is event-driven (`TickHz 0`). It holds a **generation** counter (bumped on each `start`; the client watches it to reseed its sim), relays each client's reported progress (`{lvl, h, score, lives, fin, dead}`) into a per-seat **race table** broadcast to everyone, and decides when the race is over (all present players finished or dead) and the winner (top score). A dropped (`gone`) seat no longer blocks the finish.
- **Sim state (client):** a frog (`fx` float column so it can ride a drifting log, `row`), lives, score, level, filled home slots, a per-life timer, and alive/respawn/finished/dead flags. Water lanes carry the frog (drift = log speed); falling in, getting hit, going off the edge, or timing out costs a life. **Trade-off:** the client is trusted for its own score; acceptable for a party race.
- **Flow:** `start` (host) → cross levels; fill every home slot → next level; clear the last level → finished; lose all lives → out. `over` when every player is finished or dead; winner is the top score.
- **File:** `hopper.go` (relay, 5 tests). **Client:** `hopper/` (`sim.ts` the simulation + 8 vitest cases, `GameRoom.tsx` canvas + rAF loop driving the sim over the shared `useRoom`, `levels.ts` the level set). Generic Frogger look (no totem theming), original name (not the Konami trademark). The full design, the client-side rationale and the procedural-vs-sprite art decision are in the dedicated [[TotemApp-IT-Hopper]] doc ([docs/hopper-architecture.md](hopper-architecture.md)).

### Shithead — card shedding
- **Players / type:** 2+ (adds a 52-card deck per 6 players). **Engine:** event-driven.
- **Private view:** your hand and the *values* of your face-down cards are yours; face-up cards and all counts are public. Suit is irrelevant, so a card is modelled purely by its rank (2..14), which makes multi-deck trivial.
- **State:** each player's face-down/face-up/hand (stack size 5 for 2 players, 4 for 3, 3 for 4+), the draw deck, the discard pile, direction, whose turn, who has finished (and in what order).
- **House rules:** 2 reset, 7 = next plays equal-or-lower than the card beneath it, 8 reverse, 10 burn (go again), J copies the card under it, four-of-a-kind in a row burns, **four 10s in one move wins instantly**; can't/won't play → pick up the pile; face-down cards flipped blind last.
- **Win:** shed all your cards; the last player still holding cards is the shithead. **File:** `shithead.go` (8 tests). **Client:** `shithead/ShitheadPage.tsx`.

### Durak / Perevodnoy — attack and defend
- **Players / type:** 2+ (adds a 36-card deck, ranks 6..A, per 6 players). **Engine:** event-driven. Two registered slugs share `durak.go` via an `allowXfer` flag. **Durak** (plain throw-in *podkidnoy*, no transfers) is the slug `durak-classic`; **Perevodnoy** (the throw-in + transfer variant) is the slug `durak`. The slugs predate the names and are kept so live rooms keep working. With transfers off the server never offers `canXfer`, so the Transfer control simply never appears.
- **Private view:** your hand is yours; everyone else sees only your card count. Suit matters (one suit is trump), so a card is a `{rank, suit}` pair. The turned trump card (the deck's bottom card, drawn last) and the trump suit are public.
- **State:** each player's hand, the draw deck, the trump suit, the attacker and defender seats, and the table as parallel `atk`/`def` slices (`def[i]` beats `atk[i]`; a zero rank means still undefended).
- **Flow:** the attacker leads one card; attackers throw in further cards of ranks already on the table (capped at six and at what the defender can cover). The defender beats each (higher same-suit card, or any trump on a non-trump, or a higher trump), **transfers** a same-rank card to the next player (only before any beat and while all attacks share a rank), or **takes** the pile (then is skipped). Hands refill to six after each bout, attacker first and defender last, while the deck lasts.
- **Win:** once the deck is empty, emptying your hand gets you out; the last player holding cards is the durak (everyone out together is a draw). **File:** `durak.go` (9 tests). **Client:** `durak/DurakPage.tsx` (both variants; `DurakClassicPage` wraps it with the classic config).

## Adding a new game

The engine is the fixed part; a new game is a backend `Game` plus a client page.

**Backend (`internal/game/<game>.go`)**

1. Define a struct with `out Outbox`, an `rng *rand.Rand` (seed via `rand.NewPCG`), the players/order, a `phase`, and the rules state.
2. Write a `new<Game>Game(out Outbox, seed uint64) Game` constructor.
3. Implement the `Game` interface. For a turn-based game: `TickHz()` returns `0`, `Tick` is a nop, `Joined`/`Dropped`/`ToLobby` call `broadcastViews()`.
4. Write `viewFor(seat)` returning only what that seat may see, and `broadcastViews()` looping `Outbox.Seats()`. **Build every slice with `append([]T{}, …)`** so none serialises as `null`.
5. Register the slug in `gameFactories` (`engine.go`).
6. Add a `<game>_test.go` that drives `Command` through a `fakeOutbox` and asserts the private view hides what it should, plus the win/lose transitions.

**Client (`src/web/src/games/<game>/`)**

7. A `<Game>Page.tsx` using `useRoom<V>(code, name)` + `RoomBar`. Define the view type `V` to match `viewFor`'s JSON. Render the server view; never predict.
8. Add the slug to the `GAMES` array (`GamesPage.tsx`) and a route (`App.tsx`).
9. Add a `rules.ts` entry (summary, steps, example) and i18n title/blurb keys in all three languages (`i18n.ts`). Add any CSS to `styles.css`.

**Verify** (the Go toolchain lives on the dev box): `gofmt -w internal/game/*.go && go build ./... && go vet ./internal/game/ && go test ./internal/game/`, then on the client `tsc --noEmit`, `vitest run` and `npm run build`. A smoke test is `POST /api/v1/games/rooms?game=<slug>` returning 201.

## History

The engine refactor (0.3.9) lifted Bomberman's `*Match` out of `Room` behind the `Game`/`Outbox` interfaces, proving the seam with zero behaviour change. The turn-based games were then built in the order **Codenames → The Mind → The Game → Wavelength** (0.3.9), each exercising a private-view shape, followed by **Just One, Love Letter, Decrypto and Hanabi** (0.4.0). They all run side by side on the same engine (Skyjo, the Totem Crawler, Questions and Hopper followed, then Shithead and Durak); Bomberman is the only server-side realtime `Game` among them (Hopper is realtime on screen but simulates client-side).
