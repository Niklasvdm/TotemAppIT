---
link: https://github.com/Niklasvdm/TotemAppIT
version: 0.34.0
relate to:
  - "[[ReverseProxyWAF]]"
  - "[[AuthenticationServer]]"
  - "[[TotemApp-IT-Games]]"
modified: 2026-11-07T18:00:00
---

```table-of-contents
```

# Totem Finder (IT)

**Build `0.34.0`** — the version lives in [`VERSION`](VERSION) at the repo root and is the single source of truth. `deploy.sh` reads it and stamps it into both halves: the Go binaries via `-ldflags`, the SPA via a Vite `define` at `npm run build`. Go additionally embeds the commit itself, so a binary always identifies its source, and the full stamp reads `0.4.2+a1b2c3d`.

Both stamps are shown side by side in the game's **`F3` netcode HUD** — client and server separately, because a browser serving a cached bundle is exactly how "did my deploy go out?" becomes ambiguous. A mismatch is highlighted. Bump `VERSION` when you cut a release; a plain `go build` or `npm run build` outside the deploy reports `dev`, which is itself worth knowing.

Italian translation of the Dutch **Scouts en Gidsen Vlaanderen** *Totemzoeker*. A searchable catalogue of 472 animal totems, each with a set of character traits and a description in Italian, English and Dutch. Two search modes: **exact filter** (animals that have *all* included traits and *none* excluded) and **similarity** (animals closest to a chosen trait profile).

This README describes the **target architecture** for the v2 rewrite — a Go backend + React frontend replacing the current single-file static site (see [Current state vs. target](#current-state-vs-target)). It is a living design document; the [Changelog](#changelog) tracks decisions. Work proceeds in [phases](#build-phases), one layer at a time — database and backend are **done**; currently the **frontend** (Phase 3), with the single-binary embed and CI still to come.

## Concepts

Domain terms used throughout this document, defined once here.

- **Totem** — one animal. Identified by its **slug** (`aalscholver`), not its display name, because the same animal has three names (nl/it/en) and the slug is the stable key across all of them and across the individual detail pages.
- **Trait** — a single character attribute (`coraggioso`, `solitario`). Traits are **shared** across animals and **deduplicated** — "coraggioso" is one row, referenced by every brave animal — which is what makes the trait cloud and similarity cheap to compute.
- **Similarity** — the finder's default (and only) mode: pick traits and animals are ranked by how closely their trait set matches (Jaccard overlap), each with a **% match**. Excluded traits still hard-filter. With no traits picked, it just lists everything.
- **Exact filter** — a superset/disjoint set match (has all included, none excluded). Still available on the API (`/api/v1/animals?include=…`) but **not surfaced in the UI** — the Exact/Similar toggle was removed as redundant.
- **Ingestion** — the offline pipeline that turns the source website into rows in the database: **scrape** (pull Dutch data from the SGV site) → **translate** (DeepL, nl→it/en) → **load** (upsert into the DB). Idempotent and re-runnable.
- **Projection** — serving one language. The API stores all three languages but *projects* a single `lang` into each response so the frontend never ships data it won't show. A fetched animal is joined to its `translation` row for that language in the **same query** — one round-trip, not a second fetch.

## Architecture

A three-tier application that slots in behind the existing edge (see [[ReverseProxyWAF]]): the WAF terminates TLS and rate-limits, then proxies to a **single Go binary** (`totemd`) that serves both the JSON API and the compiled React SPA (embedded via `embed.FS`). One artifact to build, one to deploy — a plain static binary dropped onto an LXC with a systemd unit (no Docker; see [Deployment](#deployment)).

```plantuml
@startuml totem-high-level
title Totem Finder — High-Level Architecture
skinparam componentStyle rectangle
skinparam shadowing false
left to right direction

actor "Scout / Leader" as user
actor "You (maintainer)" as admin

cloud "SGV Totemzoeker\n(Dutch source site)" as sgv
cloud "DeepL API" as deepl

node "Edge (existing)" {
  [NGINX + ModSecurity WAF\nTLS, rate-limit, headers] as waf
}

node "totemd — single Go binary\n(LXC + systemd)" {
  [HTTP API  /api/v1/*] as api
  [Embedded React SPA\nstatic assets] as spa
  [Ingestion CLI\nscrape · translate · load] as ingest
}

database "SQLite\nAdiantum-encrypted VFS (pure Go)\nanimals · traits · translations" as db

user --> waf : HTTPS
waf --> spa : GET / (app shell)
waf --> api : /api/v1/... (JSON)
api --> db : SQL (read)
admin ..> ingest : run on demand
ingest --> sgv : scrape (nl)
ingest --> deepl : translate nl->it/en
ingest --> db : upsert
@enduml
```

| Tier | Technology | Responsibility |
| ---- | ---------- | -------------- |
| Frontend | React + Vite + TypeScript · React Router · TanStack Query · Zustand · react-i18next | Finder UI, filter/similarity modes, animal detail pages, IT/EN/NL switching |
| Backend | Go · `chi` router · `sqlc` · **`ncruces/go-sqlite3` (pure-Go, no CGO)** + **`vfs/adiantum`** | JSON API, search/filter/similarity, serve embedded SPA, ingestion |
| Data | SQLite, **Adiantum-encrypted at rest** | Normalised catalogue; `LIKE` name/text search |
| Ingestion | Python (v1) → Go (later) | scrape → translate → load; idempotent |

**Design Decision — single binary vs. split hosting.** `totemd` embeds the built SPA rather than serving it from a separate static host. Reason: the WAF already does TLS/rate-limiting/headers, so the app needs neither; one binary means no CORS setup, no "frontend and API drifting out of sync", and a trivial deploy. If the frontend ever needs a CDN, splitting it out is a config change, not a rewrite.

### Backend internals

Layered, with dependencies pointing inward (transport → domain → data). This is the shape that teaches idiomatic Go: HTTP concerns never leak into the domain, and the domain never imports the router.

```plantuml
@startuml backend-layers
title totemd — internal layers
skinparam componentStyle rectangle
skinparam shadowing false

package "cmd/totemd" {
  [main.go\nconfig · wiring · graceful shutdown] as main
}
package "internal/api  (transport)" {
  [router (chi)] as router
  [handlers\nparse -> DTO -> response] as handlers
  [middleware\nlog · recover · request-id] as mw
}
package "internal/catalog  (domain)" {
  [SearchService\nfilter: all-incl / none-excl] as search
  [SimilarityService\nJaccard over trait sets] as sim
  [CatalogService\nlist · get by slug] as cat
}
package "internal/store  (data)" {
  [Store interface\n(SQLite today, Postgres later)] as iface
  [Queries (sqlc-generated)] as q
  [ncruces driver + Adiantum VFS\n(pure Go)] as drv
  [migrations (embedded)] as mig
}
package "internal/ingest" {
  [scraper] as scr
  [translator (DeepL)] as tr
  [loader (upsert)] as load
}
package "web/  (embed.FS)" {
  [dist/ — built React SPA] as dist
}
database "SQLite (encrypted)" as db

main --> router
main --> dist
router --> mw
mw --> handlers
handlers --> search
handlers --> sim
handlers --> cat
search --> iface
sim --> iface
cat --> iface
iface --> q
q --> drv
drv --> db
mig --> drv
scr --> tr
tr --> load
load --> iface
@enduml
```

API surface (small on purpose):

| Method / path | Returns |
| ------------- | ------- |
| `GET /api/v1/animals?lang=it&q=lupo` | Filtered list (name / free-text) |
| `GET /api/v1/animals?include=coraggioso,agile&exclude=solitario&lang=it` | Exact-filter mode |
| `GET /api/v1/animals/{slug}?lang=it` | Single animal detail |
| `GET /api/v1/animals/{slug}/similar?lang=it` | Similarity to one animal |
| `GET /api/v1/similar?include=…&exclude=…&lang=it` | Similarity to a chosen trait profile (Similarity mode) |
| `GET /api/v1/traits?lang=it` | Trait cloud for the sidebar |
| `GET /api/v1/emoji` | `{slug: emoji}` map for the finder cards |
| `GET /api/v1/animals/{slug}/image` | Animal image (see [Images](#images)) |
| `GET /healthz` | Liveness (WAF / systemd) |

### Query layer, types & parametrization

The domain talks to a small interface; `*store.Store` implements it, so handlers are testable with a fake and the Postgres swap is additive.

```go
type Catalog interface {
    ListAnimals(ctx, Filter) ([]Animal, error)
    GetAnimal(ctx, slug, lang string) (*AnimalDetail, error)
    Similar(ctx, slug, lang string, limit int) ([]Animal, error)
    ListTraits(ctx, lang string) ([]Trait, error)
}

type Filter struct {
    Lang    string   // it | en | nl (validated at the handler; default "it")
    Query   string   // free-text name match (LIKE)
    Include []string // trait keys the animal must ALL have
    Exclude []string // trait keys the animal must NOT have
}
```

**Design Decision — every SQL value is a bound parameter.** The only place SQL is assembled dynamically is the filter's `IN (…)` clause, where the *number* of placeholders varies: build the `?,?,?` string from `len(Include)`, but bind every trait value as an argument — never interpolate values into SQL. A `go vet` / `golangci-lint` gate in CI enforces this.

### Similarity (Jaccard, in SQL)

Similarity mode ranks animals by **Jaccard overlap** of trait sets:

```
Jaccard(A,B) = |A ∩ B| / |A ∪ B| = shared / (|A| + |B| − shared)
```

Computed in one SQL query (count shared traits via a join on `trait_id`, divide by the union) rather than loading every animal into Go. Dividing by the union normalises for set size, so a trait-heavy animal that happens to share a few traits does not outrank a tighter match. Identical trait sets score 1.0. Example: `adder` (7 traits) vs `schorpioen` (7, 3 shared) → 3 / (7+7−3) = **0.273**.

### Data model

The current JSON is denormalised (trait strings repeated per animal). Normalising deduplicates traits, which makes the trait cloud and similarity trivial and prevents the "same trait spelled two ways" class of bug. This schema is defined in [`internal/store/migrations/`](internal/store/migrations/) and is the single source of truth for both the Python seeder (Phase 1) and the Go store (Phase 2).

```plantuml
@startuml erd
title Data model (SQLite; Postgres-portable)
hide circle
skinparam linetype ortho
skinparam shadowing false

entity animal {
  * id : integer <<PK>>
  --
  slug : text <<unique>>
  name_nl : text
  alt_names : text
  source_url : text
}
entity trait {
  * id : integer <<PK>>
  --
  key_nl : text <<unique>>
}
entity animal_trait {
  * animal_id : integer <<FK>>
  * trait_id  : integer <<FK>>
}
entity translation {
  * animal_id : integer <<FK>>
  * lang      : text  (nl|it|en)
  --
  name : text
  description : text
}
entity trait_translation {
  * trait_id : integer <<FK>>
  * lang     : text  (nl|it|en)
  --
  value : text
}

animal ||--o{ animal_trait
trait  ||--o{ animal_trait
animal ||--o{ translation
trait  ||--o{ trait_translation
@enduml
```

**Design Decision — normalised tables vs. JSON columns.** SQLite could store `traits`/`translations` as JSON columns (closer to today's shape, fewer tables). We normalise instead because it is the more instructive relational model, it makes the Postgres migration clean, and 471 rows makes the performance difference irrelevant. Fetching an animal with its localized text stays a single JOIN (see [Projection](#concepts)); an optional `animal_localized` VIEW can hide that join from the Go queries if desired.

**Art is not in this model.** Sprites and game art are **static files**, not database rows, so they do not appear in the ERD above. Totem sprites live in `src/web/public/sprites/` (the shared atlas `totems.{png,json}`, see [Totem sprites](#totem-sprites)); game-specific art (e.g. the Crawler's tiles and monsters) follows the same pattern under `src/web/public/sprites/`. Vite copies `public/` verbatim into the built SPA, `totemd` embeds it via `embed.FS`, and it is served at the root path with no API or DB involvement. The crawler's asset layout and conventions are in the [crawler architecture doc](docs/crawler-architecture.md#assets-and-sprites). Animal **photos** are the one exception to "art is a file in the repo": they are served from `TOTEM_IMAGE_DIR` on disk (not embedded, not in git) with their credit columns in the DB (see [Images](#images)).

### Ingestion pipeline

Replaces the `scripts/*.py` chain. Idempotent: re-running only fills gaps (skip already-translated), mirroring the discipline the current DeepL script already has (`--dry-run`, skip-existing).

```plantuml
@startuml ingest-seq
title Ingestion — scrape -> translate -> load
skinparam shadowing false
actor You
participant "ingest CLI" as cli
participant "SGV site" as sgv
participant "DeepL" as deepl
database "SQLite (encrypted)" as db

You -> cli : ingest --scrape
cli -> sgv : fetch animal pages (nl)
sgv --> cli : html
cli -> cli : parse names, traits, desc_nl
cli -> db : upsert animals + traits (nl)

You -> cli : ingest --translate
cli -> db : select rows missing it/en
loop per missing translation
  cli -> deepl : translate nl -> it / en
  deepl --> cli : text
  cli -> db : upsert translation
end
cli -> cli : apply manual overrides
note right : keeps the apply_*.py correction\nlists (bad short-name translations)
@enduml
```

### Runtime request flow

```plantuml
@startuml req-seq
title Runtime — a filter query
skinparam shadowing false
actor Browser
participant WAF
participant "totemd (Go)" as go
database "SQLite (encrypted)" as db

Browser -> WAF : GET /api/v1/animals?include=agile,coraggioso&lang=it
WAF -> go : proxied (localhost)
go -> go : parse & validate params
go -> db : SELECT animals having ALL included traits\n            AND NONE excluded (+ LIKE if q=)
db --> go : rows
go -> go : project lang -> JSON DTO
go --> WAF : 200 application/json
WAF --> Browser : JSON (+ security headers)
@enduml
```

## API contract

The full contract is an **OpenAPI 3.1** spec at [`docs/openapi.yaml`](docs/openapi.yaml) (paste into [editor.swagger.io](https://editor.swagger.io) to browse). Summary:

| Method & path | Purpose | Key params / body |
| ------------- | ------- | ----------------- |
| `GET /healthz` | Liveness | — |
| `GET /api/v1/animals` | List / filter | `lang`, `q`, `include`, `exclude` |
| `GET /api/v1/animals/{slug}` | Full detail (multilingual names, image) | `lang` |
| `GET /api/v1/animals/{slug}/similar` | Similar to this animal | `lang`, `limit` (≤50) |
| `GET /api/v1/similar` | Similar to a trait profile | `lang`, `include`, `exclude`, `limit` (≤500) |
| `GET /api/v1/animals/{slug}/image` | Animal image (webp) | — |
| `GET /api/v1/traits` | Trait cloud (grouped synonyms) | `lang` |
| `GET /api/v1/emoji` | slug → emoji map | — |
| `POST /api/v1/suggestions` | Suggest a new animal | `{name, note?}` |
| `POST /api/v1/animals/{slug}/reports` | Report an animal | `{reason, note?}` |
| `POST /api/v1/games/rooms` | Open a game room | — → `{code}` |
| `GET /api/v1/games/ws` | Join a room (WebSocket) | `code`, `name`, `animal` |

Reads are unauthenticated and idempotent. The two writes are public but hardened (see [Community feedback](#community-feedback-suggestions--reports)). Admin review has **no HTTP surface** — it's the `totem-admin` CLI. The game routes are described in [Games](#games-multiplayer).

## Community feedback (suggestions & reports)

Readers can **suggest a new animal** and **report an existing one** (many totems are very Flemish-specific, so an Italian audience will hit unknowns). Both deduplicate and keep a count; a SysAdmin reviews the queue with `totem-admin` over SSH.

**Data model** (migration `0003_feedback.sql`): `suggestion(name, name_norm UNIQUE, note, count, status)` and `report(animal_id, reason, note, count, status, UNIQUE(animal_id, reason))`. Repeat submissions hit the `ON CONFLICT … DO UPDATE SET count = count + 1` upsert instead of inserting duplicates. `status ∈ {pending, accepted, rejected}` and `reason ∈ {incorrect, unknown, poor_description, other}` are enforced by `CHECK` constraints **and** in Go (defence in depth).

**Hardening of the public write path:**
- **No injection surface** — all SQL parameterized; the report `slug` is resolved to an id (unknown slug → 404, so reports can't be seeded for arbitrary strings).
- **Strict input validation** — `name` is 1–60 runes of letters/marks + ``- ' . ( )`` (no digits, no angle brackets); `note` ≤280 runes, no control chars or `< >`. Reject on violation (400).
- **Bounded body** — `http.MaxBytesReader` caps the JSON at 4 KiB; decoder rejects unknown fields and trailing data.
- **Rate limiting** — a per-IP fixed-window limiter (10 writes/min) in front of both endpoints (429 when exceeded), on top of the WAF.
- **No enumeration** — responses are always `202 {"status":"received"}`, so dup/count state isn't leaked.

```plantuml
@startuml feedback-seq
title Community feedback — submit & review
skinparam shadowing false
actor Reader
actor SysAdmin
participant "totemd (Go)" as go
database "SQLite (encrypted)" as db

Reader -> go : POST /api/v1/suggestions {name, note}
go -> go : rate-limit + validate + bound body
go -> db : INSERT ... ON CONFLICT(name_norm)\n            DO UPDATE count = count + 1
go --> Reader : 202 {"status":"received"}

SysAdmin -> go : (no HTTP) — reviews over SSH
SysAdmin -> db : totem-admin suggestions / reports
SysAdmin -> db : totem-admin accept-suggestion <id>
@enduml
```

**Review CLI:**
```
totem-admin [--db PATH] [--status pending|accepted|rejected|all] suggestions
totem-admin [--db PATH] [--status ...]                            reports
totem-admin accept-suggestion <id> | reject-suggestion <id>
totem-admin accept-report <id>     | reject-report <id>
```
It opens the same encrypted DB (needs `TOTEM_DB_KEY`) and lists entries sorted by count.

## Games (multiplayer)

The totem catalog is the content; the games are what gets people to open it at camp. The first one is a **Bomberman-style arena** where up to four players each pick a totem animal and fight on a 15×13 grid.

Since then the room layer became a shared **engine**, and fourteen more games run on it: Codenames, The Mind, The Game and Wavelength (two-team and co-op), Just One, Love Letter, Decrypto and Hanabi, Skyjo, the Questions conversation deck, the realtime road-crossing **Hopper**, and the card games **Shithead**, **Durak** and **Perevodnoy** (all scale by adding a deck per six players; Durak is plain throw-in *podkidnoy*, Perevodnoy is the transfer variant). Bomberman is the server-side realtime game; Hopper is realtime on screen but simulates client-side (see the [Hopper architecture doc](docs/hopper-architecture.md)); the rest are turn-based and rely on **per-seat private views** (you see your own hand, not your neighbour's). The sections below cover Bomberman's netcode in depth; every game, how many rooms run at once, and how they stay isolated are documented in the [games architecture doc](docs/games-architecture.md) (jump to the [game catalog](docs/games-architecture.md#game-catalog) or [multi-tenancy](docs/games-architecture.md#multi-tenancy--isolation)).

**Server-authoritative, by design.** Clients send *intent* (a direction and whether the bomb key is down) and render what comes back. All movement, collision, fuses, blasts and deaths are decided by the server, so a tampered client cannot walk through walls, teleport, drop infinite bombs or survive a blast. The cost is one round trip of input latency, which is nothing on the LAN these games are played on.

The engine layering (the `internal/game` / `internal/api` split, the single-goroutine-per-room model, multi-tenancy and idle reaping) is in the [games architecture doc](docs/games-architecture.md#package--type-structure-go). This section keeps what is README-specific: Bomberman's netcode in depth, and the totem sprite atlas.

### Netcode

- **60 Hz** authoritative tick. Every duration in the simulation is expressed in *ticks*, so changing `TickHz` changes only how finely time is sampled, never how long a fuse burns. Snapshots go out every tick during play; the lobby is silent (its state travels in roster frames) so idle rooms cost nothing.
- Snapshots use **single-letter JSON keys**, and the crate layer is sent **only on the ticks where it changed** — WebSocket delivery is ordered, so the client holds the last value it saw. That thinning lives in `Room`, not `Match`: only the Room knows what each client has already received, which is what lets a mid-round joiner be handed the full layer.
- A client that stalls has its snapshots **dropped, not queued**: each one is a complete picture, so the newest is always the one worth having.
- Remote players are rendered **one tick behind** and interpolated between the two most recent snapshots, which turns arrival jitter into smooth motion instead of sprites snapping between tiles. Snapshots live in a ref, never React state — at 60/s, `setState` would re-render the tree continuously.

#### Client-side prediction

Waiting for the server to confirm your own movement costs half a tick, plus the round trip, plus the interpolation buffer. Measured end to end that was **~55 ms** before prediction — right at the point where a grid game starts to feel floaty, and far worse once players are on the open internet rather than a LAN.

So the local player is **predicted**, and only the local player:

1. The client runs its own fixed-step loop at the server's rate. Each tick it samples the held keys, tags the input with a **sequence number**, sends it, *and applies it locally straight away*.
2. The server keeps a short per-player queue and consumes **exactly one input per tick** (holding the previous one when the queue runs dry, so a late packet costs no movement). It echoes the sequence it consumed as an **ack** in every snapshot.
3. On each snapshot the client rewinds its own player to the authoritative position, drops the acked inputs, and **replays the rest**. Those inputs are not guesses — the server is about to apply them — so replay is the same arithmetic, run early.

#### Keeping the two clocks together

That 1:1 relationship has a sting in the tail, and it is worth spelling out because the symptom is baffling otherwise. The server drains its input queue at exactly the rate the client fills it, so **the queue depth has no restoring force**. It is a random walk. One network burst, one garbage-collection pause, one backgrounded tab, and the depth steps up — and then stays there for the rest of the session, because nothing pulls it back down.

Every queued input is a tick of pure added latency before that input is simulated, and once the queue hits its bound the server starts dropping inputs. Observed in the wild: a depth of 6.5 out of 8, which is ~110 ms of self-inflicted lag on top of the real network, with inputs going missing.

The fix is a feedback loop. The server reports its queue depth in every snapshot; the client smooths that reading and nudges its own tick interval — capped at ±20%, so a bad reading can never run the clock away — until the depth settles at a shallow target. Measured: steady at **1.5**, spiking to 7 under an induced 400 ms stall, and back to **1.55** two seconds later. Before the loop existed, that spike was permanent.

The client also stops sending inputs entirely outside a round, with one neutral input on the way out: the server holds the last input it consumed when its queue runs dry, so a stale direction would otherwise keep walking you after you died.

That hold is **bounded**. Riding out a dropped frame keeps a player mid-stride moving; holding indefinitely walks their character across the arena while their client is stalled, and the moment it catches up the sprite teleports — measured at up to 1.45 tiles over a VPN, which is the largest visible jump there was. After a few ticks of silence the input is simply cleared and the player stands still, which is both what they expect and what their own prediction assumed.

#### Smoothing what is left

Over a real link some correction always survives. Applying it straight to the drawn position is what reads as the character snapping about, so the correction goes to the **simulation** immediately — it is authoritative and collision depends on it — while the **sprite** keeps its old position and glides onto the new one over ~70 ms. Past 1.25 tiles it is not a correction but a teleport (a respawn, a new round), and that snaps.

### Reconnecting

A dropped socket used to end the session permanently, which is a harsh penalty for a VPN re-keying or a laptop waking up. Now the server issues a **resume token** in every welcome frame and, when a socket drops, holds that seat — slot, name, totem and win tally — for 2 minutes, freezing the player in place rather than deleting them. The client reconnects on its own with a backoff, presents the token, and walks back into the same seat; the UI says it is reconnecting instead of offering a dead end. Tokens are compared in constant time, since the token is the only thing between a stranger and someone else's seat.

A dropped player is **frozen, not deleted**, and the round they were in is not reset while their seat is held — handing someone back a dead game is a strange reward for reconnecting in time. The lobby also keeps a slow one-per-second pulse rather than going silent, because a link that dies without closing fires no event at all: the only evidence is an absence of traffic, so the client needs something to miss. A client that hears nothing for a few seconds retires the socket **itself** and reconnects, rather than waiting for a close that will never come — calling `close()` on a dead link leaves the socket in CLOSING indefinitely.

A seat is only held for a client that **actually occupied it**. One that says goodbye is leaving on purpose, and one that never sent a single frame never really arrived — a page torn down mid-handshake, or React's development double-mount. Both release the seat immediately. Without that rule each reload leaves a ghost squatting a slot, and a four-seat room fills up with nobody in it.

That 1:1 input-to-tick relationship is what makes replay exact. It is also why `movement.ts` is a careful port of `movePlayer` in `sim.go`: **both sides run the same rules, in the same order**, and a change to one without the other shows up immediately as the sprite being yanked backwards several times a second. JavaScript numbers are IEEE 754 doubles like Go's `float64`, so identical operations in identical order give identical results.

Two details that prediction forces into the protocol: each player's **speed** (pickups change it, and the client cannot predict movement without it) and each bomb's **pass-through bitmask** (you may step off a bomb you just dropped, so without it prediction would fight the server for as long as you stood on one).

Measured after the change, reading the drawn sprite off the canvas rather than trusting the code: **keypress to visible movement, median 11 ms** (one frame), and the predicted position **converges to the server's at rest**, which is the check that proves the two rule sets agree.

A bomb press **latches** on both sides. The key is sampled once per tick, so a tap that begins and ends between two samples would otherwise be swallowed entirely.

#### The netcode HUD (`F3`)

Netcode complaints are unfalsifiable without numbers — "it feels laggy" could be the client, the server, the network or the proxy in between. **`F3`** toggles a diagnostic overlay (or `?stats=1` in the URL; the choice is remembered). It samples a few times a second, never per frame, and reads:

| Row | What it means when it goes wrong |
| --- | --- |
| `fps` | Below the tick rate: the browser, not the network. |
| `ping` | Input sent → the snapshot acknowledging it. One tick is the floor. |
| `snapshot` | Arrival gap. Should equal one tick; **bunching here is a proxy buffering WebSocket frames**, the usual production culprit. |
| `stalls` | Snapshots arriving more than two ticks late. |
| `correction` | How far reconciliation moved you, in tiles. **Near zero means the Go and TypeScript movement rules agree.** Anything visible is the stutter a player feels. |
| `jumps` | Corrections big enough to see. |
| `queue` | `srv` depth · `local` unacked · the pace correction. Depth should sit near 1.5; the percentage is how much the client's clock is being stretched to hold it there. Pinned high means added latency and dropped inputs. |
| `client` / `server` | Build stamps. A mismatch is highlighted — usually a cached bundle rather than a failed deploy. |

The header also states the tick rate and whether prediction is active, which makes "did my deploy actually go out?" a glance rather than a guess.

`stalls` and `jumps` are reported as a recent rate, not a lifetime count: a total from a burst a minute ago next to a rolling average reads as a contradiction.

On the dev box the healthy reading is: `fps 60`, `ping ~29ms`, `snapshot 16.7ms`, `correction 0.000`, `stalls 0.0/s`, `jumps 0.0/s`, `queue srv 1.5 · 100%`.

### Two things that will bite you again

- **WebSockets inherit `http.Server`'s timeouts.** `totemd` sets `ReadTimeout`/`WriteTimeout` to 10s, and hijacking a connection does *not* clear the deadlines already on it — every game socket would die after ten seconds. `gameWS` clears them per-connection via `http.ResponseController` *before* the upgrade, rather than weakening the timeouts that protect the JSON API.
- **The dev proxy breaks the same-origin check.** The WebSocket library only accepts an `Origin` whose host matches the `Host` the backend sees. In production that holds (the WAF forwards its own Host), but Vite's proxy rewrites Host to `127.0.0.1:8683` while the browser's Origin stays the dev server — a 403. `TOTEM_ALLOWED_ORIGINS` allowlists the dev origins explicitly; `run-dev.sh` sets it. It is **empty in production**, where same-origin is the whole policy.

### Rules

Classic: bombs have a 2s fuse, blast in a cross that stops at the first crate it destroys, and chain-detonate anything caught in the blast. Destroyed crates drop extra bombs, longer range or speed. You can step off a bomb you just dropped, but not back onto it. Last player standing takes the round; the host starts the next one.

The crate-free pocket around each spawn reaches **two tiles** along both axes, which must stay larger than the starting blast radius — otherwise a player's opening bomb has no survivable tile to retreat to. `TestSpawnHasARetreatFromTheOpeningBomb` pins that invariant across 200 seeds.

Room-code generation, per-IP/per-connection rate limits and frame caps (the isolation model), and how to add another game, are in the games architecture doc: [multi-tenancy & isolation](docs/games-architecture.md#multi-tenancy--isolation) and [adding a new game](docs/games-architecture.md#adding-a-new-game).

### Totem sprites

Players are drawn from a shared texture atlas (`src/web/public/sprites/totems.png` + `totems.json`): one PNG, one row per animal, one column per pose. Any animal without frames falls back to the emoji-on-a-disc, so the catalogue never needs full coverage. The loader and the per-slot animation state machine live in `src/web/src/games/bomberman/sprites.ts`; the blit is in `drawPlayer` (`render.ts`).

**The four poses the game understands**, left to right: `front` (toward the camera, for standing and downward movement), `back` (away, for upward movement), `side` (profile **facing right**, mirrored in-game for leftward movement), `defeated` (knocked out). You can ship a subset; a missing pose falls back (`back` → `front`), and a missing animal falls back to the emoji disc.

**Generating the art.** Feed this to an image model, replacing `{ANIMAL}`. The even spacing, the shared baseline, and the *absence of any baked-in shadow* are what make the result usable, so keep them:

```
A sprite sheet for a 2D top-down arcade game, drawn as ONE image containing
exactly 4 character poses in a single horizontal row, evenly spaced, each in
its own invisible 256x256 square cell.

CHARACTER: a friendly cartoon {ANIMAL}. STOCKY, BROAD and ROUNDED - chubby and
wide rather than tall or slender, short-limbed, with a big head and large dark
eyes and clear, readable species features. Natural fur / skin colours for the
animal, flat-filled. No clothing, no accessories, no props.

VIEW: three-quarter top-down perspective, camera roughly 35 degrees above the
horizon, looking slightly down at the character. The SAME camera for all 4
poses.

THE 4 POSES, left to right, in this exact order:
1. FRONT   - standing, facing the viewer, mid-stride walking, one foot forward,
             both eyes visible.
2. BACK    - facing directly away from the viewer, mid-stride walking, seen
             from behind.
3. SIDE    - in profile FACING RIGHT, mid-stride walking, legs clearly apart,
             one eye visible.
4. DEFEATED- knocked out, lying on its back, eyes as simple X marks, limbs
             splayed, comic and harmless, not gory or distressing.

STYLE: flat vector cartoon illustration, bold uniform dark outline, flat colour
fill with minimal soft shading, no gradients, no texture, no cross-hatching.
Warm, friendly, kid-appropriate, like a modern indie party-game mascot. Clean
and highly readable as a tiny icon.

COMPOSITION: draw the character LARGE - it should fill about 85-90% of its cell
in BOTH width and height, with only a thin margin, not a small figure floating
in empty space. Centred in its cell, feet resting on the SAME horizontal
baseline across all four poses. Full body visible, nothing cropped.

BACKGROUND: fully transparent. NO ground, NO drop shadow under the character,
no scenery, no frame, no cell borders, no grid lines, no labels or text
anywhere. (The game draws its own ground shadow; a baked-in one would double up
and look wrong.)
```

Notes:
- **No neckerchief / scouting kit in the prompt.** The first Beaver was drawn wearing one, but it does not belong on every animal; leave the character plain and let the species carry it. Add themed accessories by hand only for animals where you actually want them.
- Most models ignore "transparent" and hand back a flat **white** background; the splitter strips it with `--whitebg`. If your tool really does export transparency, drop that flag.

**Splitting and installing.** One command does background removal, cropping, scaling, baseline alignment, and the atlas update. It finds each figure as a **connected blob** (so a figure stays whole whatever its spacing, size or walk pose) and orders them the way you read: **rows top-to-bottom, figures left-to-right** — so a 2D grid is fine, not just a single row. It scales every frame to one size with feet on the floor and writes the row into `totems.png` + `totems.json`. Re-running an animal replaces its row; a new animal is appended. **Usually you don't pass `--poses` at all** — the script reads the frame count from how many figures it finds:

```bash
python3 scripts/make_sprites.py path/to/{animal}_sheet.png {slug} --whitebg
```

`--whitebg` strips the background to transparency, and handles both a solid colour **and a transparency checkerboard** — image tools often hand back a flattened JPEG with the checker baked in, and keying it back out is clean because those greys are far from the character's colours. Drop the flag only if the file already has a real alpha channel.

For the standard layout (same number of walk frames for `front`, then `back`, then `side`, then one `defeated`), auto-detect just works: **4 figures → statics, 7 → 2-frame walk, 10 → 3-frame walk**. For a non-standard sheet — a subset of directions, or **uneven counts** — name every figure in reading order (top-to-bottom, left-to-right), repeating a pose for its walk frames. For example a 2-row sheet of 3 front, 3 back, 4 side and 1 defeated:

```bash
python3 scripts/make_sprites.py path/to/{animal}_sheet.png {slug} --whitebg \
  --poses front,front,front,back,back,back,side,side,side,side,defeated
```

Then rebuild the SPA (`cd src/web && npm run build`) so the atlas is bundled and embedded, or reload the Vite dev server, and pick that animal in the lobby. No code change is needed to add an animal.

**Walk cycles.** Give each direction more than one frame and the game cycles them while the player moves (and stands on the first frame when idle). Recommended: **3 frames per direction** — `contact-left`, a symmetric `feet-together` passing pose, `contact-right` — which loops cleanly both ways; 2 is the readable minimum if the generator struggles to keep the character consistent across more cells. Cadence is `walkMs` in `sprites.ts` (140 ms/frame). The generation prompt for the 3-frame version (10 cells), replacing `{ANIMAL}`:

```
A sprite sheet for a 2D top-down arcade game, drawn as ONE image containing
exactly 10 frames of the SAME character in a single horizontal row, evenly
spaced, each in its own invisible 256x256 square cell, with a clear wide empty
gap between every frame.

CHARACTER: a friendly cartoon {ANIMAL}. STOCKY, BROAD and ROUNDED - chubby and
wide rather than tall or slender, short-limbed, with a big head and large dark
eyes and clear, readable species features. Natural fur / skin colours,
flat-filled. No clothing, no accessories, no props. It MUST look like the exact
same character in every single frame: identical colours, proportions and
features throughout.

VIEW: three-quarter top-down perspective, camera ~35 degrees above the horizon,
the SAME for all 10 frames.

THE 10 FRAMES, left to right, are three 3-step walk cycles plus one defeated
pose, in this exact order:
  1-3  FRONT walk (facing the viewer):   1 left foot forward, 2 both feet
       together mid-step, 3 right foot forward.
  4-6  BACK walk (facing away, seen from behind): 4 left foot forward, 5 feet
       together, 6 right foot forward.
  7-9  SIDE walk (profile FACING RIGHT): 7 left leg forward, 8 legs passing
       close together, 9 right leg forward.
  10   DEFEATED: knocked out, lying on its back, eyes as simple X marks, limbs
       splayed, comic and harmless, not gory.

STYLE: flat vector cartoon, bold uniform dark outline, flat colour fill, minimal
soft shading, no gradients or texture. Kid-appropriate indie party-game mascot,
highly readable as a tiny icon.

COMPOSITION: draw the character LARGE - it should fill about 85-90% of its cell
in BOTH width and height, with only a thin margin, not a small figure floating in
empty space. Centred in its cell, feet on the SAME horizontal baseline across ALL
frames. Full body visible, nothing cropped.

BACKGROUND: fully transparent. NO ground, NO drop shadow under the character, no
scenery, frame, borders, grid or text anywhere. (The game draws its own shadow.)
```

For a 2-frame walk, ask for **7 frames** instead: drop the middle (feet-together) frame from each direction, so each walk is just `left foot forward` then `right foot forward`, plus the defeated pose.

> Smoothing is left **on** for these (`imageSmoothingEnabled = true` in `drawPlayer`) because they are smooth cartoon drawings, not pixel art; nearest-neighbour would make them jagged at tile size.

## Database & encryption

The database is a single SQLite file, **encrypted at rest** with the Adiantum VFS from `ncruces/go-sqlite3` — a **pure-Go** driver (SQLite compiled to WASM, run via wazero; no CGO, so the build stays a static cross-compilable binary). Adiantum is a length-preserving cipher designed for storage encryption; the on-disk file is ciphertext, so a copied or leaked `.db` is unreadable without the key.

**Design Decision — native Go + file-level encryption (not SQLCipher, not disk-only).** SQLCipher would also encrypt the file but requires **CGO**, losing Go's effortless cross-compilation and static binary. Disk-level encryption (LUKS/ZFS) keeps pure Go but the secret is the *disk*, not the file — a copied file off an unlocked host is plaintext. `ncruces` + `adiantum` is the only option that gives **both** properties: pure-Go build **and** the secret travelling with the file. Trade accepted: the WASM engine is marginally slower than native C SQLite — negligible at this data size.

**Key management.** An encrypted DB whose key sits in plaintext beside it protects nothing. The key is supplied at open time from the `TOTEM_DB_KEY` environment variable, which in production is populated by a **systemd encrypted credential** (`LoadCredentialEncrypted=`, TPM-sealed on the host) — never written to disk next to the database, never committed. In development, an env var or a git-ignored `.env` is acceptable.

| Concern | Handling |
| ------- | -------- |
| At-rest encryption | Adiantum VFS (`ncruces/go-sqlite3/vfs/adiantum`), pure Go |
| Key source (prod) | systemd `LoadCredentialEncrypted=` → `TOTEM_DB_KEY` |
| Key source (dev) | env var / git-ignored `.env` |
| Network exposure | **None** — SQLite has no listener; only the local process (and root) can reach the file |
| Free-text search | `LIKE` over names/translations — FTS5 isn't in the pure-Go WASM build, and a scan over ~471 rows is sub-millisecond |

## Images

A picture per animal — **implemented** (472/472 with images; smoke-tested live).

- **Schema:** migration `0002_add_images.sql` adds `image_path` + credit columns (`image_author`, `image_license`, `image_source`) to `animal` — the first use of the migration system beyond the initial schema.
- **Serving:** `GET /api/v1/animals/{slug}/image` streams `<slug>.webp` from `TOTEM_IMAGE_DIR` (`404` when absent; slug validated against `^[a-z0-9-]+$` to block path traversal; `Cache-Control` set so the WAF can cache it). The animal-detail payload carries an `image` object with the URL **and** the attribution to display.
- **Where the files live:** `TOTEM_IMAGE_DIR` (dev `../data/images`, prod `/var/lib/totemd/images/`), **not** embedded in the binary and **not** in git. The deploy rsyncs `data/images/` to the box.
- **Attribution:** loaded from `data/images/attributions.json` into the DB by `totem-seed --attributions`; shown on the detail page (CC-BY-SA requires author + licence).

**Design Decision — images on disk, not in the binary or git.** Embedding ~471 images via `embed.FS` would bloat the binary and force a rebuild+redeploy to change a picture; committing them bloats the repo. A data directory keeps them updatable independently of releases, and `image_path` in the DB stays the single source of truth for which file belongs to which animal. WebP keeps them small; a future ingestion step can fetch/optimise them.

### Sourcing images (don't draw 471 by hand)

The animals already have Dutch common names and slugs, which map cleanly to species — so images can be fetched automatically rather than created. Candidate sources, best-first:

| Source | How to reach it | Licence | Notes |
| ------ | --------------- | ------- | ----- |
| **Wikidata → Wikimedia Commons** | nl.wikipedia article → Wikidata item → image property **`P18`** → Commons file | CC-BY-SA / public domain (per file) | **Best.** Structured, one image per species, machine-readable licence + author metadata for attribution |
| **Wikipedia REST (page image)** | `GET nl.wikipedia.org/api/rest_v1/page/summary/<title>` → `originalimage`/`thumbnail` | same as Commons | Simplest single call; the lead image, usually the species photo |
| **iNaturalist API** | `GET api.inaturalist.org/v1/taxa?q=<name>` → `default_photo` | often CC-BY / CC-BY-NC | Great fallback; check per-photo licence (some non-commercial) |
| **GBIF** | occurrence media API by species | mixed | Scientific, but quality/framing varies |
| SGV Totemzoeker site | same site the descriptions were scraped from | ⚠️ unclear/ToS | Most on-brand *if* it has images, but check their terms before scraping |
| Pexels / Unsplash / Pixabay | stock-photo APIs | free | ❌ **not species-accurate** — a "wolf" search returns *a* wolf, not the right subspecies; avoid for the catalogue |

**Recommended pipeline (an `ingest --images` step):**
1. slug → Dutch name → **Wikidata `P18`** (fall back to the Wikipedia page summary, then iNaturalist).
2. Download, **resize + convert to WebP**, write to the data dir as `<slug>.webp`, set `image_path`.
3. **Record attribution** (author + licence) alongside — CC-BY-SA legally requires it; store it in a column or a sidecar file and surface it on the detail page.
4. **Manual review pass** — the same short-/ambiguous-name trap that hit the DeepL translations applies here (a wrong Dutch name → wrong species photo), so flag low-confidence matches for a human glance.

**Design Decision — Wikidata P18 as the primary source.** It gives one canonical image per species *with* structured licence + author data, which is exactly what CC-BY-SA attribution needs — scraping arbitrary search results doesn't. Licence compliance is the real work here, not the downloading.

## Migration to PostgreSQL (later)

SQLite is deliberate for the single-node, read-heavy, 471-row reality — no server to run, patch, or back up, and zero network attack surface. The design keeps a clean path to Postgres for when (if) it is warranted, so it is a swap, not a rewrite.

**Triggers that would justify the move:**

- More than one `totemd` node needs to write concurrently (SQLite is single-writer).
- You want **DB-level authentication** (roles, SCRAM passwords, network ACLs) rather than file-key + filesystem permissions.
- Write volume or dataset size grows well beyond a hobby catalogue.

**What the migration touches — and what it doesn't:**

| Layer | Change on moving to Postgres |
| ----- | ---------------------------- |
| `internal/store` interface | **No change** — services depend on the interface, not the driver. This abstraction exists precisely for this. |
| Driver | `ncruces/go-sqlite3` → `pgx`; encryption becomes Postgres TDE/`pgcrypto` + TLS instead of Adiantum |
| Schema (`animal`, `trait`, joins, `translation`) | Near-identical; `INTEGER PRIMARY KEY` → `GENERATED ALWAYS AS IDENTITY` |
| Free-text search | Currently `LIKE` (portable as-is). If the corpus ever grows, upgrade to a `tsvector` column + GIN index on Postgres — isolated in one query, so small blast radius |
| `sqlc` | Add a `postgresql` engine target alongside `sqlite`; regenerate |
| Migrations | Keep the same ordered `.sql` files; port the one DB-specific bit (identity columns) |

**Design Decision — Store interface from day one.** The domain talks to a `Store` interface, never to SQL or a driver directly. It costs a little indirection now and makes the Postgres swap (or an in-memory fake for tests) a matter of adding an implementation, not touching the services.

## Why this stack

### Why React

The frontend is decoupled from the Go backend by the JSON API — **no JS framework pairs "better" with Go** at that boundary. The real fork was *JS SPA vs. Go-native hypermedia*; a SPA was chosen for the interactive quiz/social roadmap (see [Extensibility](#extensibility)), and within SPAs, React.

| Option | Consideration | Verdict |
| ------ | ------------- | ------- |
| **React** | Dominant ecosystem and job market; largest library/support base; mature TS/JSX; you assemble router/state yourself (React Router · TanStack Query · Zustand chosen here) | **Chosen** — ecosystem/hireability + it comfortably handles the interactive roadmap |
| Vue 3 | First-party router/state/i18n, HTML-like templates, fewer re-render footguns — marginally smoother to learn | Runner-up; edge was learning-smoothness, not capability |
| Astro | Ships zero JS for static content | Would win if this stayed a pure catalogue; the quiz/accounts need real client state |
| templ + HTMX (Go-native) | No JS build, no npm, zero JS vuln surface, one language | The interactive quiz strains HTMX's model |

**Design Decision — React.** Chosen for the largest ecosystem and job-market leverage and because it handles the interactive quiz/profile features without ceiling. Trade accepted: more assembly than Vue (routing/state are third-party choices) and manual re-render tuning. The per-library picks (React Router, TanStack Query for server-cache, Zustand for filter state, react-i18next for the trilingual UI) keep the assembled stack small and conventional.

### Why Go

Explicit goal: learn Go. It fits — a single static binary (trivial to drop onto an LXC), `embed.FS` to bundle the SPA, a strong standard library, and `sqlc` (type-safe SQL from `.sql` files) which teaches Go *and* SQL rather than hiding both behind an ORM. Choosing the pure-Go `ncruces` SQLite driver keeps `CGO_ENABLED=0`, preserving effortless cross-compilation and a dependency-light static binary.

**Design Decision — `sqlc` over an ORM (GORM).** `sqlc` generates Go from hand-written SQL, so you learn the queries you run. GORM is faster to write but hides the SQL. For a learning project at this scale, visibility beats convenience.

## Extensibility

The layered backend and normalised schema exist so that later features are **additive modules, not rewrites**. The `catalog` core (animals/traits/search) stays stable; each new capability is a new package + new tables + new `/api/v1` routes.

Two features are already envisioned:

1. **"Which animal are you?" questionnaire** — a quiz whose answers accumulate trait weights, then reuses `SimilarityService` to rank totems against that profile. Can start stateless (compute and return, store nothing).
2. **Profiles & friends** — saved quiz results, sharing, "who you and your friends are". This introduces a *user* concept and therefore authentication.

**Design Decision — delegate auth, don't build it.** The friends/profile feature needs identity, but this project will **not** implement its own login. It delegates to the existing [[AuthenticationServer]] (via the WAF's `auth_request` subrequest), so `totemd` only ever sees an authenticated subject id in a trusted header and stores app-specific data keyed to it. Reason: auth is a solved, security-sensitive concern already owned elsewhere in the stack — duplicating it would be both wasted effort and a second attack surface.

```plantuml
@startuml extended
title Target architecture with future modules (dotted = later)
skinparam componentStyle rectangle
skinparam shadowing false
left to right direction

actor User as u
node "Edge WAF" {
  [NGINX + ModSecurity] as waf
  [auth_request] as authreq
}
node "AuthenticationServer\n(existing, Flask+Argon2)" as auth

node "totemd (Go)" {
  [catalog\n(stable core)] as cat
  [quiz\n(reuses similarity)] as quiz #LightYellow
  [profile / social] as prof #LightYellow
}
database "SQLite (encrypted)" as db

u --> waf
waf --> cat
waf ..> quiz
waf ..> authreq
authreq ..> auth : verify session
waf ..> prof : + subject-id header
cat --> db
quiz --> db
prof ..> db : quiz_result · friendship\n(new tables, additive)
@enduml
```

The database grows by *adding* tables (`quiz_question`, `quiz_option`, `quiz_result`, `user_profile`, `friendship`) — the catalogue tables never change. The `/api/v1` prefix means the contract can evolve without breaking old clients.

## The real totem tradition (homage)

In Flemish/Belgian scouting a **totem** is an animal name a scout receives from their **leaders and group**, chosen to mirror their **character** — never their looks. This app is a digital echo of that rite; it should pay homage to it, not pretend to replace it.

- **When:** usually your 2nd–3rd year as a *jonggiver* (~14–15), or after your second camp.
- **A challenge first:** you're typically set a *proef* — a challenge or test by the group — that you must complete **before** you're granted your totem. It's earned, not just handed out. Proeven differ a lot per group, but they're about **personal growth and testing your own limits**, e.g.:
  - a **solo overnight / dropping** — getting yourself back to camp, or spending a night alone outdoors;
  - a **day of silence**, or a day doing everything with your non-dominant hand;
  - an **endurance or physical** task (a long hike, a demanding trek);
  - a **creative or service** assignment for the group.
- **How it's chosen:** the group and leaders then leaf through a **totemboek** — a book of animals and their traits — and pick the animal whose traits fit you best. **That is exactly what this app is: a searchable totemboek.**
- **The reveal — a campfire ceremony:** the totem is granted during a ritual moment, often at a **campfire at night**. The name is announced to the circle; in some groups the *totemisant* shouts it to the **four wind directions** while the group, standing in a circle, **whispers it back in chorus**.
- **Voortotem (adjective):** later you may get a pre-totem adjective for a standout trait — e.g. *Speelse Tuimelaar* ("Playful Dolphin"), *Opgewekte Coati* ("Cheerful Coati"). Famous ones: Baden-Powell was *Impeesa*, "the wolf that never sleeps".
- **After:** you get a sheet of your totem's traits, your totem goes on your **uniform**, and you carry it for life.

The spirit is **"Voor ons ben jij een…"** ("To us, you are a…") — *others* recognising your character. So the app is for inspiration and fun, not a substitute for the group's blessing.

**Why this project exists:** I grew up with this tradition and loved it, and wanted to do the same with my friends in another country. There was no equivalent there — so I translated the totemboek and built on top of it, which is how this app came to be.

> **Surface this in-app** as a short "How totems really work" info blurb (modal or About page), with the disclaimer above and a link to SGV. Sources: [SGV – Totemisatie](https://www.scoutsengidsenvlaanderen.be/scouts-en-gidsenleden/activiteiten/rituelen-en-totems/totemisatie), [SGV – Wat is totemisatie?](https://www.scoutsengidsenvlaanderen.be/ouders/dit-doen-scouts-en-gidsen/rituelen-en-totems/totems), [Immaterieel Erfgoed](https://immaterieelerfgoed.be/nl/erfgoederen/totemisatie-bij-de-scouts).

## "Which animal are you?" — the quiz (design)

A playful "Who am I?" questionnaire that guesses your totem. **v1 is built** — a pop-up over the finder (header button "✨ Which animal are you?"): 10 morally-grey dilemmas, each option → one real trait key, results via `/api/v1/similar`. Currently English-only and bundled in the frontend (`src/web/src/quiz.ts`). Remaining work (exclude questions, i18n, move to data/API) is in [Issues](#issues--roadmap). Design rationale below.

**Flow:** Start → a **short run (~8–12 questions, 20 max)**, one at a time (progress bar, back button) → **results**: the top-matching animals with their % and the traits you share.

**Philosophy — core profile, not a trait dump.** Aim to end on **~5–10 strong "you are" traits + 1–5 "you are not"**, not 20 scattered ones. Fewer, higher-signal questions beat many weak ones. Each answer adds only **1–2 traits**.

**Build questions around the most common traits**, so every answer splits the field fast. The ~top-20 by animal count (the question "palette"):
`social`/`convivial`/`social animal`, `adaptable`, `deft`, `fast`, `caring`, `active`, `curious`, `strong`, `quiet`, `perceptive`, `careful`, `protective`, `watchful`, `solitary`, `loyal`, `enduring`, `intelligent`, `patient`, `persistent`, `powerful`. (Rare traits make poor questions — they barely narrow.)

**Two question styles, mixed:**
1. **Forced choice** — "which is more you?", pick 1 of 3–4; each option → 1–2 **include** traits.
2. **Morally-grey would/wouldn't** (personality-test feel) — a slightly uncomfortable situation; **"I would"** adds the trait to *include*, **"I wouldn't"** adds it to *exclude*. This is what produces the "you are not" signals.

**Scoring reuses what's built:** answers accumulate an **include set** and an **exclude set** of `nl` trait keys, fed straight to `GET /api/v1/similar?include=…&exclude=…` → Jaccard-ranked animals with a % match. **No new scoring code.**

**Examples:**
```
Forced choice — "In a group, you're usually…"
  → the one leading           → include [dominant, hierarchical]
  → keeping the peace          → include [caring, social]
  → off on your own            → include [solitary, independent]
  → watching, then acting      → include [watchful, patient]

Morally-grey — "A weaker member of the group is slowing everyone down. You leave them behind."
  → I would       → include [hardened, solitary]   exclude [caring, protective]
  → I wouldn't    → include [caring, loyal]         exclude [solitary]
```

**Pieces to build:**

| Piece | What |
| ----- | ---- |
| Quiz content | ~20 questions × 2–4 options; each option → trait keys that **must exist in the dataset**. Hand-authored `data/quiz.json`. |
| API | `GET /api/v1/quiz?lang=` serves the question set; results reuse `GET /api/v1/similar`. |
| Frontend | `/quiz` route: step through questions, collect trait keys, then render results (reuse `AnimalCard` + the % badge). |
| i18n | Questions/answers need it/en/nl text — another translation surface (ties into the [data-quality](#issues--roadmap) work and the German ordering). |

**Still open for build time:** exact question count (~8–12) · whether to weight traits or keep a plain set · how many excludes before results get too narrow · saving/sharing results (needs profiles/accounts → defer, auth delegated to [[AuthenticationServer]]). Authoring the questions + trait mappings (using the palette above, ~half forced-choice / half morally-grey) is a content task — good to delegate once we lock the format.

### A second, open mode — a GROUP chooses someone's totem (design)

This is the one that truly mirrors the tradition: **the group picks a totem *for* a person.** Where the dilemma quiz is "which animal are *you*", this mode is open and collaborative. It's "*Voor ons ben jij een…*" ("To us, you are a…") made into a tool.

**The real process it models** (how it actually goes in a group):
1. The person about to be totemised **leaves the room**.
2. The group **talks about them and writes down adjectives**, then boils the list down to **3–5 that are really characteristic**.
3. They **read animals' descriptions and adjectives** until one feels right — sometimes **dropping an adjective and swapping in a better one** as they go.
4. If the person is an adult, the group also picks the **voortotem** — the adjective that goes in front of the animal.

**App flow (staged, mirrors the above):**

| Step | Screen | What it does |
| ---- | ------ | ------------ |
| 1. Warm-up | Aiding questions (static copy) | Prompts to spark discussion while they brainstorm words. No input required — just a thinking aid. |
| 2. Pick 3–5 | Trait picker, **capped** | The group commits to **3–5 characteristic adjectives** (soft cap: nudge if they add more). These are the *include* set. |
| 3. Browse & decide | Ranked animal list + full descriptions/adjectives | The app shows the best-matching animals (`/api/v1/similar`) with their traits and descriptions to read aloud; the group picks the one that fits. |
| 4. Swap (live) | Same screen | Any adjective can be **removed and replaced** at any point — results re-rank live (`applyProfile`). This is the "drop one, add a better one" step. |
| 5. Voortotem (adults) | Suggestion list | Offer adjectives for the chosen animal as the **voortotem** — final name is *Adjective + Animal*. |

**Aiding questions (step 1 copy, to prompt the group):**
- "What three words first come to mind for them?"
- "What do you rely on them for?"
- "How are they when things go wrong?" · "At a camp, what role do they take?"
- "What are they *definitely* not?" → feeds *exclude*

**Why it's cheap:** steps 2–5 reuse the trait cloud + `/similar` + `applyProfile` already built. The only new UI is the **staged framing** (leave-the-room intro → 3–5 cap → read-and-decide → voortotem), not new scoring. The 3–5 cap is the one real behavioural difference from the self-finder, and it matches how groups actually narrow it down.

## Build phases

Work proceeds one layer at a time. Each phase is independently testable and leaves the tree in a clean state.

| Phase | Scope | Language / tools | Status |
| ----- | ----- | ---------------- | ------ |
| **1 — Database** | Normalised schema + migrations, seed from `data/animals.json`, data-integrity + query tests | SQL + Python (`sqlite3`, stdlib) | **Done — tests green** |
| 1b — Encryption | Wrap DB access in `ncruces` + Adiantum (needs Go) | Go | **Done — encrypted store + tests green on the dev LXC** |
| 2 — Backend | `Store` interface, queries, `chi` API, similarity/filter services, tests | Go | **Done — store/api/main + Go seeder; server smoke-tested on the box (all endpoints, encrypted DB)** |
| 3 — Frontend | React SPA, embedded via `embed.FS` | React + Vite | **In progress — finder, detail (multilingual names, images), quiz, info + suggest/report modals, i18n + SVG flags, all wired to the live API. Remaining: embed into the binary** |
| 4 — CI/CD & deploy | Workflows, vuln scanning, LXC/systemd deploy | GitHub Actions, Terraform | **Partial — `deploy.sh`/`update.sh`/`backup.sh` + systemd unit done; GitHub Actions workflows not yet wired** |

### Running (dev)

**Quickest (on the dev LXC):** `cd ~/totem-it && ./run-dev.sh` — builds the backend, seeds the DB if needed, and starts both the API and the React dev server; it prints a `http://<box-ip>:5173` URL to open. Ctrl-C stops both. To iterate: edit `src/web/` locally, `./infra/sync.sh root@<box>` from a second terminal, and the browser hot-reloads.

**How code reaches the box (there is no `git` on it).** The dev LXC is not a git checkout — it is an **rsync mirror** of your local working tree. So the flow is: `git pull` updates your *laptop* (Go and web alike) → [`infra/sync.sh root@<box>`](infra/sync.sh) pushes that tree to `~/totem-it` on the box (this *is* the "push"; it rsyncs everything under `src/`, Go source included) → `run-dev.sh` on the box runs `go build` against the freshly-synced sources and restarts. Consequences:

- **Go changes** need a `run-dev.sh` re-run (it recompiles — no hot-reload). Go module deps in `go.mod`/`go.sum` are pulled by that `go build` automatically.
- **Frontend changes** hot-reload after a `sync.sh` (Vite HMR); no restart needed.
- **Dependency changes** (a new `package-lock.json`, e.g. after a pull) need a one-off `npm install` on the box, because `run-dev.sh` only installs when `node_modules` is missing:
  ```bash
  ./infra/sync.sh root@<box>                                   # laptop -> box (Go + web)
  ssh root@<box> 'cd ~/totem-it/src/web && npm install'        # only when deps changed
  ssh root@<box> 'cd ~/totem-it && ./run-dev.sh'               # rebuild Go + restart both
  ```

Manual steps (what the script automates):

```bash
cd src                                   # the Go module lives here
export TOTEM_DB_KEY=<your-key>           # the Adiantum encryption key
go run ./cmd/totem-seed --db totem.db --force   # loads ../data/animals.json into the encrypted DB
TOTEM_DB_PATH=totem.db go run ./cmd/totemd      # serve on 127.0.0.1:8683

curl localhost:8683/healthz
curl "localhost:8683/api/v1/animals/adder?lang=it"
curl "localhost:8683/api/v1/animals/adder/similar?lang=it&limit=3"
```

Config is env-only: `TOTEM_ADDR` (default `127.0.0.1:8683`), `TOTEM_DB_PATH`, `TOTEM_IMAGE_DIR` (default `../data/images`), `TOTEM_ALLOWED_ORIGINS` (dev-only; see [Games](#games-multiplayer)), `TOTEM_TRUSTED_PROXIES` (CIDRs/IPs whose forwarding headers are believed), the logging knobs `TOTEM_LOG_LEVEL` (debug|info|warn|error, default `error`) / `TOTEM_LOG_FORMAT` (text|json) / `TOTEM_LOG_DIR` (+ `TOTEM_LOG_RETENTION_DAYS`, default 14), `TOTEM_ROOM_IDLE_TIMEOUT` (default 5m), and the key as either `TOTEM_DB_KEY` or `TOTEM_DB_KEY_FILE` (a path — used by the systemd credential in deploy).

**Design Decision — schema-first in Python.** Go is not yet installed in the dev environment, and the schema/data are identical whether the file is later opened plain or through the Adiantum VFS. So Phase 1 nails the data model against the real 471-animal dataset using Python's built-in `sqlite3`, fully tested, before any Go exists. Encryption is a *how-you-open-it* concern layered on in Phase 1b once the Go toolchain is in place — it does not change a single table.

## Project structure

Mirrors the conventions of [[ReverseProxyWAF]] and the other repos so it is instantly familiar.

All application code lives under `src/`: the Go module, and the React app at `src/web/`. Everything else at the root is data, tooling, infra and docs.

```
totem-it/
├── src/                       # ── all application code ──
│   ├── go.mod, go.sum         #    the Go module (run `go` commands from here)
│   ├── cmd/
│   │   ├── totemd/            #    the server binary (serves :8683 by default)
│   │   └── totem-seed/        #    loads data/animals.json into the encrypted DB
│   ├── internal/
│   │   ├── api/               #    chi router, handlers, Catalog interface, DTOs
│   │   ├── ingest/            #    load animals.json into the store (+ images later)
│   │   ├── store/
│   │   │   └── migrations/    #    *.sql schema — shared by Go and the Python seeder
│   │   ├── quiz/              #    (later) questionnaire
│   │   └── profile/           #    (later) saved results + friends
│   └── web/                   #    (Phase 3) React app; dist/ embedded via embed.FS
├── data/
│   ├── animals.json           # canonical source-of-truth dataset (472 animals)
│   └── images/                # scraped animal images + attributions (gitignored)
├── scripts/
│   ├── seed_db.py             # Phase 1: build & seed a plain SQLite DB (dev/testing)
│   ├── db_test.py             # Phase 1: schema + data-integrity + query tests
│   └── *.py                   # scrape/translate/image pipeline
├── infra/                     # disposable dev/test LXC (Terraform + bootstrap + sync.sh)
├── deploy/
│   ├── totemd.service         # systemd unit (key injected via env/credential)
│   └── totemd.env.example     # EnvironmentFile template (dev)
├── hardening/                 # harden.sh
├── .github/workflows/         # lint · test · scan · build · release (see CI/CD)
└── README.md
```

No `Dockerfile` / `docker-compose.yaml` — this ships as a static binary + systemd unit (see [Deployment](#deployment)).

## CI/CD, testing & supply chain

Testing and dependency scanning are first-class requirements for this project, not afterthoughts — the pipeline **fails** on a missing test gate or a known-vulnerable dependency. Even Phase 1 ships with a runnable test suite ([`scripts/db_test.py`](scripts/db_test.py)).

### Testing strategy

```plantuml
@startuml testpyramid
title Testing pyramid
skinparam shadowing false
skinparam rectangle {
  BackgroundColor #f4faf4
  BorderColor #2c5f2e
}
rectangle "E2E (Playwright)\nfilter -> detail -> lang switch -> quiz\nfew, slow, high-confidence" as e2e #ffe8cc
rectangle "Integration\nstore vs. real SQLite · API via httptest\nmoderate count" as integ #e8f4e8
rectangle "Unit\nsearch filter · similarity math · React components\nmany, fast, cheap" as unit #d8ecd8
rectangle "Data-integrity check\nevery slug has it/en/nl · no orphan traits · schema valid\n(guards ingestion — Phase 1 already has this)" as data #e8eef4

unit -[hidden]up- integ
integ -[hidden]up- e2e
e2e -[hidden]up- data
@enduml
```

| Layer | Tooling | What it covers | Why it matters here |
| ----- | ------- | -------------- | ------------------- |
| Data integrity (Phase 1) | Python `unittest`, in-memory DB | Every slug has all three languages; no orphan traits; `LIKE` name search returns known rows; filter/similarity match a brute-force oracle | Ingestion is the riskiest input — fails the build before bad data ships |
| Unit (Go) | `go test`, table-driven | Filter set logic, Jaccard similarity, DTO projection | Pure functions, highest value per line |
| Integration (Go) | `go test` + temp/in-memory SQLite | `sqlc` queries, migrations, encrypted-store round-trip | Catches SQL/schema mistakes a unit test can't |
| API (Go) | `net/http/httptest` | Handlers end-to-end (params → JSON) | Verifies the contract the frontend depends on |
| Unit/component (React) | Vitest + React Testing Library | Filter store, pill logic, rendering | Fast feedback on UI logic |
| E2E | Playwright | Golden path in a real browser against the built binary | Proves the whole thing works |

**Design Decision — tests use throwaway databases.** Every test opens an in-memory or temp-dir SQLite and drops it on teardown; no test writes to a checked-in file, and generated artifacts (`*.db`, `build/`) are git-ignored. Cleanup is a no-op — nothing to delete, nothing to reset.

### Supply-chain / vulnerability scanning

Third-party vulnerabilities are scanned on every PR — this was a deliberate addition, not an add-on.

| Target | Tool | Catches |
| ------ | ---- | ------- |
| Go modules | **`govulncheck`** (official, call-graph-aware — flags only vulns you actually reach) | Vulnerable Go dependencies |
| npm / React | **`osv-scanner`** (OSV DB, reads lockfiles) — stronger than bare `npm audit` | Vulnerable JS dependencies |
| Go source | **`gosec`** (via `golangci-lint`) + optionally **CodeQL** | Insecure code patterns (SAST) |
| Built binary | **Trivy** / **Grype** (filesystem scan of the release binary) | CVEs in transitive libs |
| Repo | **gitleaks** | Committed secrets (`DEEPL_API_KEY`, `TOTEM_DB_KEY`) |
| Ongoing | **Renovate** | Auto-PRs for dependency updates so vulns get patched fast |

### Pipeline

```plantuml
@startuml cicd
title CI/CD (GitHub Actions)
skinparam shadowing false
skinparam activity {
  BackgroundColor #e8f4e8
  BorderColor #2c5f2e
  DiamondBackgroundColor #f6f3ee
}
start
:PR opened / push;
partition "CI — every PR" {
  :lint\ngofmt · go vet · golangci-lint (incl gosec)\neslint · prettier · tsc;
  :test\ngo test -race -cover · vitest\nPython data-integrity suite;
  :scan\ngovulncheck · osv-scanner\ngitleaks;
  :build\nvite build -> embed -> go build (CGO_ENABLED=0)\nTrivy scan of the binary;
  :E2E\nPlaywright vs. built binary;
}
if (main / tag?) then (yes)
  partition "CD" {
    :publish\nGitHub Release (static binary);
    :deploy\nsystemd pull + restart on LXC/VPS\n(same pattern as update-waf.sh);
    :smoke test /healthz;
  }
else (no)
  :report coverage on PR;
  stop
endif
stop
@enduml
```

Workflow files, matching the [[ReverseProxyWAF]] naming convention:

| Workflow | Trigger | Does |
| -------- | ------- | ---- |
| `lint.yml` | PR, push | Format + static analysis (Go + React) |
| `test.yml` | PR, push | All test layers + coverage gate |
| `scan.yml` | PR, push | `govulncheck`, `osv-scanner`, `gitleaks` |
| `release.yml` | tags | Build static binary, Trivy scan, publish GitHub Release |
| `deploy.yml` | after release | Fetch binary to LXC/VPS, restart systemd, smoke `/healthz` |
| `renovate` | scheduled | Dependency PRs (Go modules + npm) |

**Design Decision — coverage gate, not coverage worship.** The gate blocks a *drop* in coverage on the core packages (`catalog`, `store`), not an arbitrary global percentage. Chasing a global number rewards testing trivial getters; guarding the core rewards testing the logic that actually breaks.

## Deployment

Ships as a **static binary + systemd unit** on an LXC (or VPS), behind the WAF, TLS via certbot — no Docker. This is the payoff of a pure-Go single binary and matches the "no Docker, no unnecessary dependencies" aesthetic of the WireGuard repo; it also avoids the Docker-in-LXC nesting requirement. See [[ReverseProxyWAF]] for the edge configuration that fronts it.

```plantuml
@startuml deploy
title Deployment topology
skinparam componentStyle rectangle
skinparam shadowing false

cloud Internet
node "Edge WAF host" {
  [NGINX + ModSecurity\ntotem.nvdm.eu] as waf
}
node "LXC / VPS (Debian)" {
  [totemd binary\n:8683 localhost only] as bin
  [systemd unit\nLoadCredentialEncrypted -> TOTEM_DB_KEY_FILE] as sysd
  database "encrypted totem.db\n/var/lib/totemd/ (0600)" as vol
  sysd --> bin
  bin --> vol
}
Internet --> waf : HTTPS
waf --> bin : proxy_pass (localhost / tunnel)
@enduml
```

The unit is [`deploy/totemd.service`](deploy/totemd.service). The **encryption key is injected via the environment**, never baked into the binary: in production via a TPM-sealed systemd credential exposed as `TOTEM_DB_KEY_FILE` (the plaintext key lives only in-memory for the one process); for a dev box, a root-only `EnvironmentFile` ([`deploy/totemd.env.example`](deploy/totemd.env.example)) with `TOTEM_DB_KEY`. The unit also applies systemd hardening (`ProtectSystem=strict`, `NoNewPrivileges`, dropped capabilities, `StateDirectory`).

**Design Decision — no Docker.** A static Go binary has no runtime dependencies, so a container adds registry/daemon/nesting overhead and an image-scanning surface for no benefit at this scale. Deploy is `scp` the binary + `systemctl restart`. (If a fully self-contained binary across differing glibc versions is ever needed, a musl-static build restores that — a build-flag change, not an architecture change.)

**One-command deploy.** [`deploy/deploy.sh`](deploy/deploy.sh) builds the static `linux/amd64` binaries (`totemd`, `totem-admin`, `totem-seed`), ships them (atomic rename, safe while the service runs) plus the **assets** (`emoji.json`, `images/`) to `/var/lib/totemd/data/`, then restarts `totemd` (which applies pending migrations) and healthchecks it:

```
./deploy/deploy.sh root@host                 # binaries + data + restart
./deploy/deploy.sh root@host --install-unit  # also (re)install the systemd unit
```

> **Asset paths must be absolute.** systemd gives the service no useful working directory, so the CWD-relative defaults (`../data/...`) would resolve against `/` — the emoji map would come back empty and every animal image would 404. The unit sets `TOTEM_EMOJI_FILE` / `TOTEM_IMAGE_DIR` explicitly, and `totemd` logs a startup warning if either asset is missing. **First-time setup** still needs a one-off seed on the host (`totem-seed`, see the env for the key) to populate the encrypted DB.

**`deploy.sh` needs Go only where it builds** — locally by default, or on a `--builder` host (e.g. the dev LXC, which already has Go) so your workstation needs nothing:

```
./deploy/deploy.sh root@host --builder root@dev-lxc
```

### Operations scripts

All four take an optional **`user@host`** first argument and run over SSH on that host (like `sync.sh`/`deploy.sh`), so you trigger them from your workstation — no need to SSH in first. Omit it to run locally on the host.

| Script | What it does | From workstation |
| ------ | ------------ | ---------------- |
| [`deploy/deploy.sh`](deploy/deploy.sh) | Build (local or `--builder`) + ship binaries & assets + restart + healthcheck. | `./deploy/deploy.sh root@HOST` |
| [`deploy/update.sh`](deploy/update.sh) | Keep a **build host** current: apt upgrade, Go toolchain, npm + `npm ci`. `--deps` also bumps deps, then builds + tests. | `./deploy/update.sh root@HOST` (repo at `REMOTE_REPO`, default `/root/totem-it`) |
| [`deploy/upgrade-prod.sh`](deploy/upgrade-prod.sh) | Keep a **prod host** current: `backup.sh --stop` first, fix unreadable apt keyrings (a `0600` keyring breaks `apt-get update` for the `_apt` user), apt upgrade + autoremove, then verify `totemd` + `/healthz` and report if a reboot is due. `--restart` also restarts `totemd`; `--no-backup` skips the backup. | `./deploy/upgrade-prod.sh root@HOST` |
| [`deploy/backup.sh`](deploy/backup.sh) | Timestamped, gzipped, rotated snapshot of the encrypted DB (`KEEP=` retention; `--stop` for a consistent copy). Cron-friendly. | `KEEP=30 ./deploy/backup.sh root@HOST` |

Examples:
```
./deploy/backup.sh root@192.168.10.200              # back up prod from your laptop
./deploy/update.sh root@192.168.10.195 --deps       # update + bump deps on the build box
./deploy/upgrade-prod.sh root@192.168.10.200        # back up + OS-upgrade prod
```

> The backup is **ciphertext** (Adiantum), so it's safe to store offsite — but it's only restorable with the same `TOTEM_DB_KEY`. **Back the key up separately** (not beside the backups). `update.sh` targets a build/dev host (toolchain + source); a prod host that only runs the binary is maintained with `upgrade-prod.sh` (OS packages) + a `deploy.sh` redeploy (new code).

### Dev vs. Prod

Two environments from the **same Terraform config**, isolated by **workspace** (separate state) and tfvars — see [infra/README → Production environment](infra/README.md#production-environment). Prod gets its own container (`vmid`/IP), `onboot=true`, hostname `totem-prod`, and DNS `totem.nvdm.eu` (vs `dev.totem.nvdm.eu`), all driven by [`infra/env/prod.tfvars`](infra/env/prod.tfvars.example):

```
cd infra/lxc && terraform workspace new prod
2026-10-02terraform apply -var-file=../env/prod.tfvars
./deploy/deploy.sh root@<prod-ip> --builder root@<dev-ip> --install-unit
```

### Seeding & adding animals

The **data load does not run on startup** — `totemd` only applies DB **migrations** (idempotent, tracked in `schema_migrations`), never the seed. Seeding is the separate `totem-seed` CLI, run once. So adding animals is a deliberate step, not something that re-runs and breaks.

To **add or edit animals on a live database**, edit `data/animals.json` and run `totem-seed --merge`:

- `--merge` **upserts by slug** without clearing the catalogue. Existing animal **ids are preserved**, so community **reports survive** (they reference `animal.id`). It rebuilds each touched animal's trait links and prunes orphaned traits.
- `--force` is the opposite: it **DELETEs every animal + trait** and reloads, which **cascade-wipes all reports**. Use it only for a from-scratch rebuild, before you have feedback data.
- plain (no flag) refuses if the catalogue is non-empty — a safety default.

```
# safe on prod: add the new animals from animals.json, keep everything else
TOTEM_DB_KEY=… totem-seed --db /var/lib/totemd/totem.db \
  --data /var/lib/totemd/data/animals.json --merge
```

### Adding a new animal — the process

Follow this whenever you accept a suggestion or add an animal. (The **Capybara** in 0.3.4 was done exactly this way, as a worked example.)

1. **Research with real sources.** Facts from Wikipedia; character/temperament from the Flemish totem tradition (SGV) where it exists. Get the **nl / it / en** names — Dutch is the canonical source language, so the slug is Dutch-derived and lowercase (`^[a-z0-9-]+$`).
2. **Write original descriptions** (nl/it/en) in your own words — do **not** copy the totemboek verbatim (see [Data provenance](#data-provenance--licensing)). **No em-dashes or hyphens as sentence connectors** — use periods, commas, parentheses.
3. **Reuse existing traits** where possible so similarity + synonym-grouping work. Keep `traits_nl[i]` / `traits_it[i]` / `traits_en[i]` index-aligned, and for an existing `nl` key the it/en **must match the dataset's existing translation** (merge upserts `trait_translation`, so a mismatch rewrites that trait everywhere). Look them up first:
   ```bash
   python3 - <<'PY'
   import json; d=json.load(open("data/animals.json")); want={"rustig","sociaal"}
   for a in d:
     for i,k in enumerate(a.get("traits_nl",[])):
       if k in want: print(k, a["traits_it"][i], a["traits_en"][i]); want.discard(k)
   PY
   ```
4. **Add the entry** to `data/animals.json`.
5. **Picture (required).** Find a licensed image — **Wikimedia Commons** (CC0 / CC-BY / CC-BY-SA) or **Pexels** — square-crop to ~512px **webp** at `data/images/<slug>.webp`, and add `{author, license, source_url}` to `data/images/attributions.json`. (Wikimedia imageinfo API gives the url + `Artist` + `LicenseShortName`.)
6. **Emoji.** If the keyword engine can't map the slug, add an `OVERRIDES` entry in `scripts/build_emoji_map.py`, then regenerate: `python3 scripts/build_emoji_map.py` (should keep paw-fallbacks at 0).
7. **Merge it in** (non-destructive, preserves reports) and reload: `totem-seed --merge --attributions …/attributions.json`, then restart `totemd` so the new emoji map loads.
8. **Close the loop:** `totem-admin accept-suggestion <id>`.

## Current state vs. target

The repository currently ships the **v1 static site**: a single ~650 KB `index.html` with the full dataset embedded as JSON in an inline `<script>`, plus 471 pre-generated `animals/<slug>.html` pages, built by the `scripts/*.py` pipeline. The v2 architecture above replaces the embedded-data/static-generation approach with the API + SPA described here. Migration is incremental (see [Build phases](#build-phases)): the same `data/animals.json` seeds the new database, so no data is lost.

## Data provenance & licensing

The catalogue originates from the **Scouts en Gidsen Vlaanderen** *Totemzoeker*: the Dutch descriptions were scraped from there and machine-translated to IT/EN. This has a copyright dimension *(not legal advice)*:

- **Animal names and trait lists are facts** — not copyrightable; reusing them is fine.
- **The descriptions are copyrightable expression.** Scraping + translating + republishing them is a **derivative work**, so there is real copyright risk for a public app — translating and attributing them does **not** remove it.

Mitigations, best-first:
1. **Ask SGV for permission / a licence.** This is an on-mission use (a tool for Italian scouts) — they may well agree, or even collaborate.
2. **Rewrite the descriptions in original wording.** Facts are free to reuse; original expression sidesteps the derivative-work issue — and doubles as the quality cleanup (tracked below).
3. Keep a clear source attribution + link regardless (good faith; doesn't cure copyright).

**Current decision (2026-10-01):** keep the descriptions **as-is for now** — the project is personal and non-commercial, which materially lowers the *practical* risk (not legal certainty). Source is credited. Revisit (permission or original rewrite) before any commercial use or wide public release.

## Security Considerations

| Concern | Design Decision / Risk / Mitigation |
| ------- | ----------------------------------- |
| At-rest encryption | **Decision:** Adiantum-encrypted SQLite (pure Go). **Risk:** key stored beside the DB defeats it. **Mitigation:** key from systemd encrypted credential → `TOTEM_DB_KEY`, never on disk in plaintext. |
| DB network exposure | **Decision:** SQLite has no listener. **Benefit:** zero remote DB attack surface; only the local process/root can reach the file (`0600`, dedicated user). |
| TLS & rate-limiting | **Decision:** not handled by `totemd`; the WAF does it; the app binds localhost only. **Risk:** direct access bypasses the WAF. **Mitigation:** never publish the app port. |
| Authentication (future) | **Decision:** delegated to [[AuthenticationServer]] via WAF `auth_request`; `totemd` trusts a subject-id header. **Risk:** spoofed header if reachable directly. **Mitigation:** same localhost-only binding. |
| Supply chain | **Risk:** vulnerable third-party deps. **Mitigation:** `govulncheck` + `osv-scanner` + Trivy in CI, Renovate for updates — build fails on a known-reachable vuln. |
| Secrets | **Risk:** `DEEPL_API_KEY` / `TOTEM_DB_KEY` leaking into git. **Mitigation:** env/systemd-credential only; `gitleaks` in CI; `.gitignore` covers `.env` and `*.db`. |
| SQL injection | **Mitigation:** `sqlc` parameterised queries (Go); parameterised queries in the Python seeder — no string-built SQL. |
| Data integrity | **Risk:** ingestion writing partial/bad data. **Mitigation:** the Phase-1 data-integrity test gate blocks a build with missing languages or orphan traits. Migration `0006` rebuilds the `question` table with foreign keys on, which cascades to `question_vote`; it stashes the votes in a TEMP table across the drop and restores them (regression-tested in `store_test.go`). |
| Content-Security-Policy | **Decision:** the served SPA document (`index.html`) carries a strict CSP: `default-src 'self'`, `script-src 'self'` (no inline script; the build emits a single hashed module), styles/fonts limited to self + Google Fonts, `connect-src 'self' ws: wss:` for the same-origin game socket, `object-src 'none'`, `frame-ancestors 'none'`. **Risk:** an injected script executing in the page. **Mitigation:** defence in depth on top of React's escaping; API/JSON and static-asset responses are unaffected. |
| Client IP trust (rate limiting) | **Decision:** per-IP limits key off the client IP derived from forwarding headers only when the peer is a `TOTEM_TRUSTED_PROXIES` proxy; `X-Forwarded-For` is read **right-to-left**, taking the first hop outside the trusted set. **Risk:** a client prepending a spoofed left-most `XFF` hop to escape its rate-limit bucket. **Mitigation:** the left-most (attacker-controlled) value is never used; `X-Real-IP` from a trusted proxy wins. |
| Game WebSocket abuse | **Decision:** the `/api/v1/games/ws` upgrade is now behind the per-IP fixed-window limiter (60 handshakes/min) like the other write routes. **Risk:** handshake-flood DoS, or brute-forcing room codes to join a stranger's room. **Mitigation:** the limiter caps the handshake rate; room codes are crypto-random and seats are capped. Detached write/ping pump goroutines now `recover()` so a panic there cannot crash the process. |
| Room-pool exhaustion | **Decision:** on top of the global `maxRooms = 200` cap, one client may hold at most `maxRoomsPerIP = 10` rooms open at once (`429` past that). **Risk:** a single IP creating rooms up to the global cap and holding them until the idle reap, denying rooms to everyone else. **Mitigation:** the per-IP concurrent cap bounds any one client's share; the count is keyed by the trusted client IP and released when a room is deleted or reaped. |

## Potential Improvements

- Port the Python ingestion to Go once the serving side is stable (single language, single toolchain).
- Server-side caching / ETags for the (rarely-changing) catalogue responses.
- The quiz and profile modules (see [Extensibility](#extensibility)).
- Trait-level i18n search (search traits in any of the three languages).
- Per-animal [images](#images) (migration `0002`, a data dir, and the image endpoint).
- musl-static build for a fully self-contained binary across glibc versions.
- The [PostgreSQL migration](#migration-to-postgresql-later) when a trigger condition is met.

## Issues & Roadmap

Lightweight tracker. `[BUG]` broken · `[FEATURE]` new capability · `[ENHANCEMENT]` improve existing · `[CHORE]` infra/cleanup.

### Open

**Games**
- `[DONE]` **Questions game (conversation / prompt deck)** shipped in 0.25.0: an event-driven game where a drawn question is shown to the whole room, anyone can draw the next, and category piles narrow the draw across three groups: six personal piles (icebreaker, getting-to-know-you, deep, relationship, know-yourself, playful), four topic piles (science-tech, society-history, culture, big-questions), and an opt-out 18+ `intimate` pile (original authored content, hidden by a SFW toggle). 721 prompts total as of 0.26.0. Per-question **like/dislike** and a **suggest-a-question** path travel over HTTP (`POST /api/v1/questions/{slug}/vote`, `/question-suggestions`) because the in-room game has no DB handle; the existing in-room **report-a-problem** flag is reused unchanged. The catalogue is seeded from `data/questions.json` (686 prompts curated from CC BY `jackships/conversation-topics`, English first; it/nl await a DeepL pass) into the `question` table and loaded into an in-memory deck at startup. Review via `totem-admin question-suggestions` / `low-rated-questions`. Full design in [docs/questions-game-analysis.md](docs/questions-game-analysis.md).
- `[ENHANCEMENT]` **Rename the crawler's "Pilfer" action** to a word players grasp at a glance (e.g. **Loot** or **Snatch**). It is correct English but uncommon enough to read as made-up. Change the player-facing copy only: `SPECIAL_INFO.pilfer` (name + blurb) and the button label/`title` in `src/web/src/games/crawler/{data.ts,actions.tsx}`, plus the it/en/nl strings once in-game i18n lands. Keep the internal `actPilfer` / `"pilfer"` slug and command unchanged so saves, tests and the wire protocol are untouched.
- `[DONE]` **Crawler: floor-loot seeding rule (explore vs lay).** The chance is set by **how** a base-path tile is laid, not by its contents: an **EXPLORATION** lay (a hero stepping onto a fresh frontier) **always** has a **flat 30%** for **≥1** loose consumable (and ~40% of those a second piece); a proactive **LAY-phase** tile (where enemies spawn) has a **1-in-6** chance of one. Service tiles (shop / healing / portal), hazard rooms and the boss lair seed nothing; the Vault and fog room seed their own (`populateVault` / `populateFogRoom`, the latter L1 = always a cache, L2+ = 50/50 cache-or-ambush). Enemy kill drops (`dropFrom`) are separate. Implemented in `seedTileLoot` (`crawler_objects.go`).
- `[BUG]` **Crawler: enemy stat badges overflow the tile and overlap across tiles.** `.cr-mon-badge` (the `🛡 ❤ 💥 ✊` line) is `white-space: nowrap` with no width cap, and nothing up the chain (`.cr-sq` / `.cr-squares` / `.cr-tile` / `.cr-cell`) clips, so a badge wider than its 1/3-tile square spills past the tile border and collides with the neighbour's. Fix: constrain and clip the badge, or keep only HP inline on the map and move the full stats to the existing `.cr-mon-stats` hover (tap-reveal on mobile). Separately, `assignMonsterSquares` overflow dumps extra robots on the walkable centre (square 4) and the client `tile.monsters.find(m => m.square === sq)` then paints only one of any stacked robots, so a crowded tile silently hides a robot; give overflow robots their own square and offset-render if a square ever holds more than one.
- `[ENHANCEMENT]` **Crawler: more trap / hidden rooms deeper in, replacing normal crossings.** `mixableSpecialTiles` (`crawler_deck.go`) adds a single Trap (L3+) and a single sensor-Fog/hidden room (L2+) regardless of depth, bolted on top of the path tiles. Scale the Trap and Fog counts up per level and drop the `ttCross` count in `levelPathCounts` to match, so trap/hidden rooms progressively replace plain crossroads as the run goes deeper.
- `[BUG]` **Crawler: co-located creatures are not all drawn.** `tilecell.tsx` uses `tile.monsters.find(m => m.square === sq)`, so when two creatures share a square only the first is painted and the other vanishes from the board. Render every monster on the square (`filter` + a small per-index offset / tight cluster, the same treatment the stacked hero pawns need), so nothing is silently hidden.
- `[DONE]` **Crawler: floor loot stacks (and hides) after only a few items because `dropGround` uses walkable squares only.** `dropGround` (`crawler_objects.go`) spreads loot across free **walkable** squares — the centre (4) plus the open doorways (`crawlerWalkable`) — then stacks on an occupied square once those run out. A dead-end or Vault has only **2** walkable squares, so the **3rd** item lands on top of another (a straight tile the 4th, etc.), even though loot is picked up **tile-wide** (stand anywhere on the tile) and so could just as well sit on the unused corner squares. The client then hides the overflow: `tilecell.tsx` renders `loot.map((l, i) => …)` with **no per-index offset** (unlike monsters/hero pawns), so co-located loot draws exactly on top of itself and only the top item is visible/clickable. Fixed: `dropGround` now falls back to any free square (all nine, corners included) before it stacks, and `tilecell.tsx` offset-renders co-located loot the same way monsters/hero pawns are, so items spread out and none is hidden.
- `[DONE]` **Crawler (mobile): the enemy stat badge collides with neighbouring hero pawns and is unreadable.** On a crowded tile the `.cr-mon-badge` (`🛡/❤/💥/✊`, `tilecell.tsx`) renders next to its sprite but overlaps the hero pawns on the adjacent square and is partly clipped by the tile edge, so the enemy's stats can't be read — e.g. the Vespex lair shows only a stray `🛡5 … 3` sitting over the party. Position the badge adaptively (flip so it stays clear of the pawns and inside the tile) and raise it above `.cr-pawn`; compounds the badge z-order / overflow bugs above. Fixed: dropped `.cr-mon`'s `z-index` so the badge (z:3) floats above the pawns (z:2) while the sprite stays below them, and added a `badge-left` flip on the rightmost column (`sq % 3 === 2`) so it stays inside the tile.
- `[DONE]` **Crawler: enemies you can't reach are still tappable/selectable for attack.** `tilecell.tsx` sets `selectable = !!combat && monster.alive` for every living monster on the board, so a monster on a far tile (not the active hero's tile, not a legally engageable square) still highlights and can be selected even though no attack is possible — e.g. an enemy across the map. Gate selectability on reachability (the hero's own tile / an actually attackable square), not just `alive`, so only enemies you can fight are interactive. Fixed: `selectable` now also requires the monster to be in `attackTargets(view, me)`, exposed to the board as `combat.reachable` (a set of `tileId-monsterId` keys).
- `[BUG]` **Crawler: you can't tell which enemy an attack button targets.** With several hittable enemies the `Attack:` buttons (`actions.tsx`) are near-identical (`👹 A{armour} · ❤{hp} ✓`) and have no visual link to the sprite on the board, so you don't know which creature you are hitting. Tie each attack button to its enemy: on hover/focus (and tap) glow/glare the matching board sprite, and ideally share a marker or colour between the button and the enemy.
- `[DONE]` **Crawler: monster sprites no longer overflow the tile top (dead enemies on the Vespex lair).** The 0.22.0 clip fix constrained the stat badge, not the sprite: `.cr-enemy` is 2.4rem (boss 3rem) inside a 1/3-tile square and `.cr-tile` / `.cr-squares` had no `overflow` clip, so a monster on a top-row square (and its destroyed frame) spilled above the tile border, as the dead robots on the Vespex boss tile showed. Fixed (0.22.1): `.cr-tile` now sets `overflow: hidden`, so every sprite stays inside its own tile.
- `[BUG]` **Crawler (mobile): the enemy stats sit behind the sprite and can't be read.** `.cr-mon-badge` is fixed to the sprite's right (`position: absolute; left: 100%`) and lives in `.cr-mon` (`z-index: 1`) while a sibling `.cr-pawn` is `z-index: 2`, so on a narrow tile a hero or boss sprite paints over the badge. Make the badge side adaptive (flip left / above / below by the square's position so it stays inside the tile) and raise it above the pawns so nothing covers it.
- `[FEATURE]` **Crawler: show how many tiles are left in the pile and the boss closing in.** The view already sends `deckLeft` (and `grace`); surface it in the HUD/overlay as a tiles-remaining count with a 'boss approaching' cue as the pile runs low (the boss sits in the final tiles), and show it on the first turn as a short orientation. A precise 'boss in N' would need a new view field; `deckLeft` alone is enough for a first cut.
- `[BUG]` **Crawler: your hero pawn is hard to see on a boss tile (Vespex).** The boss holds the lair centre (square 4) and heroes are pushed to the surrounding side squares, meant to draw above monsters. The cross-tile bleed is fixed (0.22.1: `.cr-tile` clips its contents, so a hero on a top doorway square no longer paints onto the neighbouring tile, though it may now be cropped slightly at the tile's top edge). What remains is the layout: the boss sprite is oversized (`.cr-enemy.boss` 3rem, larger than its 1/3-tile square) and can still cover the pawn, and on mobile the on-pawn overlay sits over your own pawn. Give boss tiles a dedicated arena layout: the boss locked large and centred, with hero pawns clearly arranged on the surrounding side squares, above the boss and inside the tile. Apply to every boss.
- `[I18N]` **In-game copy is English-only** for the nine party games and the Totem Crawler. Titles and blurbs exist in it/en/nl, but the in-room strings do not; translate them.
- `[PLAYTEST]` **Real multi-player playtests** are still pending for the party games and the crawler.
- `[FEATURE]` **2D totem sprites in Bomberman**: the atlas pipeline shipped (0.3.9) with a growing roster; what remains is art for more animals and, optionally, real 4-direction walk cycles. Adding one is art-only: cut `front`/`side`/`defeated` frames, append a row to `totems.png`, add the slug's rects to `totems.json`. Pick 8-12 camp favourites rather than the whole catalogue (a board mixing sprites and discs reads as "these are special", not "the rest are broken").
- `[DONE]` **Crawler art is complete.** Every boss (Mossback via the bear; Vespex, Pylon, Thornstag, Hauler, Vultrix, Teslacrane, Widowframe, Ramhead, The Core) has a sprite, plus the Hardened-Core **weak-point**; the robots (Scrapling, Hulk, Jammer, Grappler, and the **Sentry** reusing the bruiser sheet by choice) and all totems are done; and all three biome tilesets (woodland, ruins, machine) are in. The sprite template and tileset prompts live in the [[TotemApp-IT-Crawler]] Project Logs.

**Finder & data**
- `[DONE]` **Embed the built SPA into `totemd`** via `embed.FS` + SPA-fallback routing: wired (`go build -tags embed`, `internal/web/embed_on.go`), and `deploy.sh` builds the SPA then the embedding binary, so prod is a single binary serving API + UI. (Phase 3 complete.)
- `[DONE]` **All 472 animals now have images.** The last 27 (disambiguation-page common names) were scraped by pointing the pipeline at each specific species (e.g. kiwi→*Apteryx*, zebra→*Equus quagga*, mol→*Talpa europaea*), keeping only CC/public-domain results with author + licence recorded. Run `totem-seed --attributions` on deploy to load the new attributions into the DB.
- `[ENHANCEMENT]` **Emoji refinement**: paw fallbacks are 0; the ~316 family-level "category" emoji could still be refined from `data/emoji-review.md`.
- `[FEATURE]` **"Which animal are you?" quiz**: v1 built (finder pop-up, 10 EN dilemmas). TODO: morally-grey **exclude** questions; translate prompts to it/nl; move questions to `data/quiz.json` + a `/api/v1/quiz` endpoint; a mobile entry point; more questions covering `loyal`/`brave`/`deft`/`enduring`. Gates the German translation; profiles & friends later (auth via [[AuthenticationServer]]).
- `[FEATURE]` **German (DE) translation**: a DeepL script exists but needs tweaking. **Only after** IT + EN are of sufficient quality **and** the quiz ships.
- `[FEATURE]` **Group mode**: a second, open flow where a *group* chooses someone's totem together (mark adjectives that fit / don't): see [the design](#a-second-open-mode--a-group-chooses-someones-totem-design).
- `[FEATURE]` **Suggest a voortotem** (adjective) for your matched animal, as a nod to the tradition.
- `[FEATURE]` **Request adding a trait/adjective**: animal requests shipped (0.3.0); trait requests, and scaffolding a draft row from an accepted suggestion, remain.

**Infra & security**
- `[DONE]` **Structured logging (`log/slog`)** shipped in 0.18.0: a quiet default logger (`TOTEM_LOG_LEVEL`, default `error`) plus an always-on verbose channel for connection lifecycle (drop / reconnect / supersede / join-fail / room-deleted / reaped) and a per-command game/crawler debug trace; optional per-day log files with retention (`TOTEM_LOG_DIR` / `TOTEM_LOG_RETENTION_DAYS`). The DB key is never logged. **Still open:** an HTTP access-log middleware and a per-connection id minted at accept (the transport-level `conn` trace).
- `[ENHANCEMENT]` **Prod `:8683` is reachable directly on the LAN**: `totemd` binds `0.0.0.0` and the WAF is on a separate host, so the API can be hit without TLS/ModSecurity/edge rate-limiting. Restrict prod `:8683` to the ReverseProxy-WAF only (host firewall or a tunnel). Deferred 2026-10-03.
- `[ENHANCEMENT]` **CI/CD + vuln scanning** designed but not yet wired: GitHub Actions build/test/scan, see [CI/CD](#cicd-testing--supply-chain).
- `[LEGAL]` **Descriptions** kept as-is for now (non-commercial, source credited: see [Data provenance](#data-provenance--licensing)); revisit (SGV permission or an original rewrite) before any commercial/wide release.

### Done
- `[FEATURE]` **Ten multiplayer games on the shared engine** (plus the Totem Crawler): Codenames, The Mind, The Game, Wavelength (0.3.9), then Just One, Love Letter, Decrypto, Hanabi (0.4.0), plus **Skyjo** (0.4.15); each with per-seat private views, a rules card and 3-language titles.
- `[FEATURE]` **Totem Crawler V0**: original co-op dungeon crawler (0.4.1), heavily iterated through 0.4.15 (tiles, characters, combat, specials, sprites).
- `[FEATURE]` **Crawler multi-level + boss pool (0.4.15)**: six levels across three biomes (Woodland/Ruins/Machine), each drawing a named boss from its pool; ten bosses with signature specials (Adaptive Plating, Summoner I/II/III, Jammer Field, Shockwave, Hardened Core, Overload, Split, Enrage) wired into combat; Courage resets and health refills between levels. Vespex and Pylon sprites ingested; the rest use the generic boss art.
- `[FEATURE]` **Crawler objects / loot economy (0.4.15)**: the note's 16 objects (8 permanents, 8 consumables) with their Courage costs, effects and drop weights; the kangaroo shop (buy with Courage, restocks each level), robot/boss drops, and a 3-slot pack carried across levels. 16 icons ingested (`make_objects.py`). Torch and Grounding Boots are ownable but inert until hazards/statuses exist.
- `[FEATURE]` **Game engine**: `Game` interface + `Outbox` + slug registry; Bomberman refactored onto it (0.3.9). Cross-game join guard, 8 KiB command cap and per-seat frame dedupe (0.4.15).
- `[FEATURE]` **"Report a problem" for games**: `game_report` table, moderation CLI, a flag in every room bar (0.4.1).
- `[SECURITY]` **Frontend dev-server vuln cleared**: vite 5 → 7, `npm audit` 0 vulnerabilities (0.3.9).
- `[DATA]` **Descriptions + names complete**: all 472 animals carry it/en/nl descriptions; en/it names validated (0.3.9).
- `[CHORE]` **Deploy scripts**: `deploy.sh`/`update.sh`/`backup.sh` + a prod Terraform workspace (0.3.x).
- `[BUG]` Duplicate trait chips (synonyms collapsing in translation) → grouped by label (0.2.8).
- `[BUG]` Similarity mode returned 0 → real trait-profile endpoint `/api/v1/similar` (0.2.8).
- `[BUG]` 35 wrong/untranslated English names → Wikidata-validated corrections (0.2.9).
- `[BUG]` Raccoon showed a bear emoji → `wasbeer` → 🦝 (0.2.11).
- `[FEATURE]` "Similar totems" is now a vertical list with traits + description (0.2.11).
- `[CHORE]` `run-dev.sh` hardened with a backend health-check after a silently-empty page (0.2.10).
- Defaults set to English UI + dark theme (0.2.10).
- `[BUG]` An animal could show the same translated trait twice (e.g. lion: *trots*+*fier* → "proud" ×2) → per-animal trait labels de-duplicated (0.2.13).
- `[BUG]` Name search missed lower-ranked animals in similarity mode (e.g. Beaver) → full-catalogue name search annotated with match % (0.2.30).
- `[BUG]` Latent INNER JOIN on `translation` could drop animals lacking a name row in a language → `LEFT JOIN` + `nameProjection` fallback (0.2.30).
- `[BUG]` Latent cross-group include/exclude conflict (quiz key vs chip group) → group-aware store add/remove (0.2.30).
- `[FEATURE]` Community suggestions + reports with moderation CLI (`totem-admin`); hardened write endpoints (0.3.0).
- `[FEATURE]` OpenAPI 3.1 contract at `docs/openapi.yaml` (0.3.0).
- `[BUG]` Flag emoji not rendering on Windows → inline SVG flags (0.3.0).
- `[BUG]` Prod emoji/images failing (CWD-relative defaults) → absolute asset env + startup warnings (0.3.0).

## Changelog

The full dated, semver-tagged changelog now lives in [CHANGELOG.md](CHANGELOG.md) (moved out of this README in 0.4.15 to keep it navigable). The [Issues & Roadmap](#issues--roadmap) above stays here.

## References

- [Scouts en Gidsen Vlaanderen — Totemzoeker](https://www.scoutsengidsenvlaanderen.be/) (source data)
- [React](https://react.dev/) · [Vite](https://vitejs.dev/) · [TanStack Query](https://tanstack.com/query) · [Zustand](https://zustand-demo.pmnd.rs/) · [react-i18next](https://react.i18next.com/)
- [chi router](https://github.com/go-chi/chi) · [sqlc](https://sqlc.dev/) · [ncruces/go-sqlite3](https://github.com/ncruces/go-sqlite3) · [Adiantum VFS](https://pkg.go.dev/github.com/ncruces/go-sqlite3/vfs/adiantum)
- [Playwright](https://playwright.dev/) · [Vitest](https://vitest.dev/)
- [govulncheck](https://pkg.go.dev/golang.org/x/vuln/cmd/govulncheck) · [osv-scanner](https://github.com/google/osv-scanner) · [gitleaks](https://github.com/gitleaks/gitleaks) · [Trivy](https://trivy.dev/)
- [DeepL API](https://www.deepl.com/docs-api)
