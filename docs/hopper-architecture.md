---
link: https://github.com/Niklasvdm/TotemAppIT
version: 0.33.0
relate to:
  - "[[TotemApp-IT]]"
  - "[[TotemApp-IT-Games]]"
modified: 2026-11-07T18:00:00
---

```table-of-contents
```

# Hopper: architecture & art

Hopper is the Frogger-inspired race in the games suite: each player crosses their own board of road and river lanes, filling the home slots at the top before the timer runs out, and the highest score when everyone has finished or run out of lives wins the round. This document is the architecture of record for the one feature that makes Hopper different from every other game on the engine: the simulation runs **entirely client-side**, and the server is reduced to a lobby plus a shared scoreboard. It also records why the art is **procedural** (drawn on a canvas, no image files) and what it would take to swap in sprites, because that question keeps coming up and the answer is worth writing down once.

Hopper is one more `Game` on the existing multiplayer engine (see [[TotemApp-IT-Games]] for the engine). What is unusual is not the game but where the simulation lives: every other turn game is server-authoritative, and the only other realtime game (Bomberman) simulates on the server at 60Hz. Hopper simulates in the browser and reports discrete progress up to the server, so there is nothing in the network hot path and the frog moves at the display's refresh rate.

> [!note] Status: built and verified on DEV
> Server: `internal/game/hopper.go` (lobby + scoreboard relay, event-driven `TickHz 0`) with `hopper_test.go`. Client: `src/web/src/games/hopper/` — `sim.ts` (the pure simulation, unit-tested in `sim.test.ts`), `levels.ts` (the level set and the obstacle function, mirrored from the old Go levels), `GameRoom.tsx` (input, the one render+sim loop, and the procedural renderer), `HopperPage.tsx` (setup + room shell), `types.ts` (the wire DTOs). Art is **generated top-down sprites** under `src/web/public/sprites/hopper/` (cut by `scripts/make_hopper.py`), blitted by the renderer with the original canvas drawing kept as a per-asset fallback.

## UML notation

The one diagram below is PlantUML, rendered inline by Obsidian and forced monochrome on a white canvas so it stays readable in any theme. It is a sequence diagram showing who simulates what. Arrows read as usual: a solid arrow is a message, a dashed arrow is the reply or a derived push.

## Why the simulation is client-side

The old Hopper was server-authoritative at 30Hz: the frog's position, log-riding, traffic and collisions all lived in Go, and the browser only predicted the discrete hop and waited for the next snapshot to confirm everything else. Over the NGINX+ModSecurity WAF that meant every ride down a log and every near-miss was gated on snapshot cadence plus round-trip time, which read as constant input lag. The fix follows from a property of the game itself:

| Property | Consequence |
| --- | --- |
| Each player crosses their **own** board | No player's actions affect another's board, so there is nothing to reconcile between clients. |
| Obstacles are a **pure function of time** | `obstacleAt(lane, t, cx)` is a periodic train with no random state; given the level and the clock, both sides compute the identical layout. |
| Boards are **deterministic** and seeded by a generation counter | A client can (re)build its board from the `gen` the server sends, with no per-tick server input. |

Because the board is independent and deterministic, keeping the simulation on the server bought nothing except latency. Moving it into the browser removes the network from the hot path entirely: hops, traffic, log-riding, collisions, the per-life timer and lives all resolve locally and render every frame. The server never sees a frog position. It only learns the discrete progress the client chooses to report (level, home slots filled, score, lives, finished, dead), which is all the shared scoreboard needs.

The trade this makes is honest and worth stating: the client is **authoritative over its own score**, so Hopper is not cheat-resistant. That is acceptable here (a friends-and-family party game, no stakes, no ranking that matters), and it is called out in [Security](#security). A competitive version would move the simulation back to the server and eat the latency, or add server-side plausibility checks on the reported progress.

### Who simulates what

```plantuml
@startuml
skinparam shadowing false
skinparam backgroundColor #FFFFFF
skinparam monochrome true
skinparam defaultFontColor #111111

participant "Browser A\n(sim.ts)" as A
participant "Browser B\n(sim.ts)" as B
participant "hopperGame\n(relay)" as S

A -> S : start (host)
S -> S : gen++, reset race
S --> A : state {gen, race}
S --> B : state {gen, race}
note over A, B : each client reseeds its own\nlocal board from gen

loop every animation frame
  A -> A : step(dt) + render
  B -> B : step(dt) + render
end

A -> S : progress {lvl,h,score,lives,fin,dead}
S --> A : state {race}
S --> B : state {race}
note over S : relay only; never\nsimulates a frog

B -> S : progress {... fin:true}
S -> S : all present players done?
S --> A : state {ph:over, win}
S --> B : state {ph:over, win}
@enduml
```

## Concepts

- **Lane** is one horizontal row of a board. Its `kind` is **safe** (grass, no hazard), **road** (traffic kills on contact), **water** (an obstacle is a log you ride, empty water drowns you), or **home** (the goal row of slots). A road and a water lane carry the same obstacle machinery with opposite survival rules: on a road the obstacle is lethal, on water the obstacle is the only safe footing.
- **Obstacle train** is the periodic pattern of blocks (`block` cells long, `gap` cells apart, moving at `speed` cells/second in `dir`) that fills a lane. `obstacleAt` answers "is column centre `cx` on a block at time `t`?" and `obstacleRects` returns the visible blocks to draw. Both are pure functions of time, computed identically in `sim.ts` (for collision) and in the renderer (for drawing), so what you see is exactly what kills you.
- **Home slot** is one opening in the hedge of the home row. Landing within `HOME_SNAP` of an open slot's column fills it and spawns the next frog; landing on the hedge costs a life. Filling every slot on a level awards a bonus and advances to the next level.
- **Generation (`gen`)** is the round counter the server bumps on each start. Clients watch it and reseed their local sim when it changes, which is how a fresh round reaches every browser without the server driving the boards.
- **Progress** is the discrete snapshot a client reports up: `{level, homes, score, lives, finished, dead}`. It is the only thing the server stores per player, and it drives the race panel every seat sees.

## The simulation (`sim.ts`)

The simulation is a plain state object stepped by elapsed time. It holds no React state and no DOM; `GameRoom.tsx` owns one `Sim` in a ref and steps it from the render loop.

```ts
export interface Sim {
  level: number;      // index into LEVELS
  fx: number;         // column, fractional while riding a log
  row: number;        // current lane
  bestRow: number;    // furthest lane this crossing (forward scoring)
  lives: number;
  score: number;
  homes: boolean[];   // which home slots are filled
  homesDone: number;
  alive: boolean;
  respawn: number;    // seconds until respawn while !alive
  timeLeft: number;   // seconds left this life
  finished: boolean;  // cleared the last level
  dead: boolean;      // out of lives
  t: number;          // elapsed seconds: the obstacle clock
}
```

Two entry points drive it:

- `hop(s, dx, dy)` moves the frog one cell on a physical keypress (`dy = +1` is forward, toward the home row), clamps to the board, and scores `FWD_POINTS` for each **new** furthest row reached. The landing cell is judged on the next `step`, not inside `hop`, so a hop onto water does not resolve until the frame ticks.
- `step(s, dt)` advances the clock by `dt` seconds and resolves the current cell. It **clamps `dt` to `MAX_DT` (0.1s)** so a backgrounded tab that wakes up after seconds does not teleport the frog across a lane; it ticks the respawn delay while dead, decrements the per-life timer, then calls `resolve`.

`resolve` is the rule table, one branch per lane kind:

| Lane | On an obstacle | Off an obstacle |
| --- | --- | --- |
| **home** | (n/a) land on the nearest open slot within `HOME_SNAP`: fill it, score, spawn or advance | land on the hedge: lose a life |
| **water** | ride the log: `fx += dir * speed * dt`; carried off the board edge loses a life | drown: lose a life |
| **road** | hit by traffic: lose a life | safe |
| **safe** | (no obstacles) | safe |

Scoring: `FWD_POINTS` 10 per new row, `HOME_POINTS` 50 per slot, `LEVEL_BONUS` 200 plus `2 x timeLeft` for clearing a level. `HOP_START_LIVES` is 3.

## The level set (`levels.ts`)

Five levels of rising speed and density: Backroad, Rush Hour, White Water, Gridlock, The Rapids. A `Level` is a width, a list of lanes bottom-to-top (index 0 is the start row, the last is the home row), the home-slot columns, and a per-life time budget. The whole set is data, so adding or tuning a level is a literal edit with no code change.

The obstacle function is the contract that keeps collision and rendering in step:

```ts
// true if column-centre cx sits on a lane obstacle at time t seconds.
export function obstacleAt(l: Lane, t: number, cx: number): boolean {
  if (l.block <= 0) return false;
  const p = l.block + l.gap;               // one period = block + gap
  let u = (cx - l.offset - l.dir * l.speed * t) % p; // phase at this column
  if (u < 0) u += p;
  return u < l.block;                      // inside the block, not the gap
}
```

> [!warning] Keep the two obstacle readers identical
> `obstacleAt` (collision) and `obstacleRects` (drawing) must describe the same train, or the frog dies on empty water or rides an invisible log. They are both in `levels.ts` for exactly this reason: one file, one source of the train geometry.

## The server relay (`hopper.go`)

The server is a lobby and a scoreboard, nothing more. It is event-driven (`TickHz 0`, a nop `Tick`) like the turn games, and it handles exactly two kinds of message:

- **`start` / `restart`** (host only): bump `gen`, reset every player's progress, broadcast. The `gen` bump is the signal every client watches to reseed its local sim.
- **`progress`** (any seat, only during play): store the reported `{lvl, homes, score, lives, fin, dead}`, tally a win the first time a player reports `fin`, then `checkOver`.

`checkOver` ends the round once every **present** player has finished or died; a seat whose socket has dropped (`gone`) no longer blocks the finish, so one disconnect cannot hang the race. The winner is the highest score, ties broken by the lowest seat. The `snapshot` is the race table (`[]hopRaceDTO`) plus phase, `gen` and winner, built with the nil-slice guard (`if s.Race == nil { s.Race = []hopRaceDTO{} }`) so the client never does `.map` on `null`.

Because the server never simulates, the whole file is small and the tests are about the relay, not physics: start bumps `gen` and resets, progress updates the race line, progress is ignored outside play, the round ends when all present players are done with the winner decided by score, and a gone seat does not block the finish.

## The client loop (`GameRoom.tsx`)

One `requestAnimationFrame` loop does everything: compute `dt` from the last frame, `step` the sim, render the board, and throttle a `progress` report up.

**Input.** On desktop, one hop per physical keypress (arrows or WASD; `e.repeat` is dropped so holding a key does not machine-gun hops). On touch, **tap-to-move**: a tap on the board hops toward wherever it lands relative to the board centre (`onCanvasTap` picks the dominant axis: tap above the centre to go up, left to go left, and so on). There is no d-pad. A one-line hint shows the control scheme on touch devices only.

**Camera.** The tile size is `max(cssW / lvl.w, MIN_TILE)`: on a wide screen the whole board fits across the width; on a phone that would make the tiles tiny, so they are clamped to `MIN_TILE` (44px) and the board becomes larger than the view. Two eased follow cameras (`render.cam` vertical, `render.camX` horizontal) then keep the frog about 58% down the view and horizontally centred, each clamped to the board and each a no-op on an axis whose board already fits. Rows outside the camera window are culled. On mobile the canvas also takes a taller 4/5 aspect so the zoomed board has vertical room.

**Hop animation.** A keypress stamps `render.hopStart` and a `faceRot` for the travel direction. While the hop plays (`HOP_MS`), the renderer shows the leap frame, lifts the frog through a `sin` bounce arc, and rotates it to face; then it settles to the idle frame. The frog's displayed position still eases toward the sim (`render.fx/row`), which also carries the continuous drift while riding a log, separately from the discrete hop.

Two gotchas are baked into the code and must stay:

- **The render loop is keyed on the canvas being shown, not on mount.** The canvas is only in the DOM once there is a view (not while connecting, on the wrong game, or closed). An effect that starts the loop at mount finds `canvasRef.current` null and never restarts when the canvas later appears, which renders a blank board. The loop effect is therefore guarded by `boardShown` and lists it as a dependency.
- **Progress is reported on change plus a slow heartbeat, never per frame.** `progressSig` is the discrete slice (`level|homesDone|score|lives|finished|dead`); the loop only sends when it changes or once a second, so a 60fps sim does not become a 60Hz uplink.

## Art: generated sprites over a procedural fallback

The board draws from **generated top-down sprites** (`src/web/public/sprites/hopper/`), blitted in `GameRoom.tsx`. Vehicles and the frog use `blitFit` (aspect-preserving, mirrored for left-moving lanes, rotated for the frog's facing), drawn slightly inset in their cells so road shows around a car and the frog reads a touch smaller than its tile. The **log is stretched** to fill its whole logical block instead, because a log can be up to 4 cells long (longer than the sprite's aspect) and a frog riding an end cell must have timber under it, not open water. Each draw site keeps its original canvas drawing (`drawCar`, `drawLog`, `drawFrog`, the lane fills) as a **fallback**: `img(name)` returns the sprite only once it has loaded, so a missing or still-loading PNG falls through to the procedural shape and the board never blanks. The frog also has a **hop animation** (leap frame + bounce arc + facing rotation) and the camera is **Frogger-style** (zooms in, follows the frog on both axes; see [The client loop](#the-client-loop-gameroomtsx)).

The sprites were **generated, not sourced**, because the preference was to not hand-draw assets and **no single permissively-licensed kit covers Hopper**. A Frogger board needs, in one consistent style, a frog, road vehicles, a river with rideable logs, water, and a home row. The closest CC0 (public-domain) options each cover only half:

| Source | License | Has | Missing |
| --- | --- | --- | --- |
| [Frogger Assets](https://opengameart.org/content/frogger-assets) (theMinesAreShakin, OpenGameArt) | CC0 | road/water/grass tiles, logs, lilypads, crocs, animated frog | road vehicles |
| [Flopper sprites](https://opengameart.org/content/flopper-frogger-sprites) (WaffleKilometer, OpenGameArt) | CC0 / public domain | 6 vehicles, 3 trains, 2 backgrounds, pickups, a character | logs, lilypads, water |
| [Kenney Roguelike Modern City](https://kenney.nl/assets/roguelike-modern-city) | CC0 | top-down roads, cars, city tiles | river, logs, frog |
| [Kenney Platformer Pixel](https://kenney.nl/assets/platformer-art-pixel) | CC0 | side-view platformer props, characters | cars, roads, water, top-down anything |

Everything else found (the [GameDev.net Frogger pack](https://www.gamedev.net/projects/992-frogger-asset-pack/), most of the [itch.io frog-tagged assets](https://itch.io/game-assets/tag-frog)) is either CC-BY / CC-BY-SA (attribution and share-alike obligations) or CC-BY-NC (non-commercial, and 3D Blender models rather than sprites). To ship sprites you would therefore either stitch the two CC0 OpenGameArt packs and accept two clashing pixel styles, or adopt one pack and redraw the missing half to match. Both are real art work, so rather than stitch or redraw a pack, the set was **generated** to spec with the prompt method below and cut into `sprites/hopper/` by `scripts/make_hopper.py`. The procedural shapes remain as the fallback.

### Assets (the inventory, now wired)

This is the complete set a Hopper board needs, matched one-to-one to the generated PNGs and the draw site each one replaces. Everything is **top-down**, tile-aligned to a square cell, with a transparent background (terrain tiles stay opaque, tiled across a lane). "Variants" is how many distinct images the renderer uses.

| Asset | Used for | Files (`sprites/hopper/`) | Draw site / fallback | Notes |
| --- | --- | --- | --- | --- |
| **Frog (player)** | the hopper itself | `frog-idle.png`, `frog-hop.png` | frog blit / `drawFrog` | One top-down frog, rotated by the renderer for all four hop directions; the hop frame plays during a leap. |
| **Vehicles** | road-lane traffic | `car-0..3.png`, `truck-0..3.png` | car blit / `drawCar` | 4 colours each; `block>=2` lanes use the truck, shorter ones the car. Mirrored for left-moving lanes. |
| **Log** | rideable water obstacle | `log.png` | log blit / `drawLog` | One log, aspect-fitted across the obstacle's `block` length. |
| **Terrain** | lane backgrounds | `grass.png`, `road.png`, `water.png`, `hedge.png` | per-column tile / lane fill | Opaque squares tiled per cell; road carries its own dashed line, hedge backs the home row. |
| **Home slot** | the goal openings | `slot.png` | slot blit / drawn circle | One marker per open `homeCol`; a filled slot shows a small frog on top. |

Not needed by the game: crocodiles, turtles, diving logs, snakes, or any second hazard type. The level data (`levels.ts`) only ever produces cars on roads and logs on water, so this set is complete.

The following subsections record the sourcing research and the exact prompts that produced the set (kept so the art can be regenerated or extended consistently).

| Asset | Used for | Variants needed | Current procedural source | Notes |
| --- | --- | --- | --- | --- |
| **Frog (player)** | the hopper itself | 1 idle, ideally + facing (4 dirs) and a mid-hop frame | `drawFrog` (`COL.frog` / `COL.frogDark`) | Must read clearly on both grass and dark water. A sitting-on-log pose is a nice-to-have, not required. |
| **Car / vehicle** | road-lane traffic | 4 colours x 2 facings (left / right) | `drawCar` (`COL.car` 4-colour palette, `dir`) | Headlights mark the leading edge. Obstacle length is 1 to 2 cells (`block`), so a car spans 1 to 2 tiles; a longer "lorry" sprite for `block=2` lanes is optional polish. |
| **Log** | rideable water obstacle | 1, stretched to length | `drawLog` (`COL.log`, end caps) | `block` runs 2 to 4 cells; the sprite is stretched to fill the whole block (cut with zero margin) so a frog on an end cell is on timber, not water. |
| **Grass tile** | safe lanes (start + median) | 2 shades (checkerboard) | `COL.grass` / `COL.grassAlt` lane fills | Alternating shades give the rows depth; a single tile works if it reads as grass. |
| **Road tile** | road lanes | 1 + lane-line detail | `COL.road` / `COL.roadLine` | Asphalt fill plus an optional dashed lane line. |
| **Water tile** | river lanes | 1 | `COL.water` lane fill | Should read as "deadly unless on a log." |
| **Home row** | the goal hedge + slots | 1 hedge fill + 1 open-slot graphic (x5 slots per level) | `COL.homeBg` / `COL.hedge` + `COL.slot` | Five slots per level (`homeCols`); a filled slot can reuse the frog or a lilypad marker. |

Not needed by the current game: crocodiles, turtles, diving logs, snakes, or any second hazard type. The level data (`levels.ts`) only ever produces cars on roads and logs on water, so a set covering the seven rows above is complete. A single coherent CC0 top-down pack (e.g. Kenney Modern City for the road half) plus a drawn or sourced frog, log and canal to match would satisfy the whole table.

### How the sprites are wired

`scripts/make_hopper.py` is the pipeline (the Hopper counterpart of the crawler's `make_enemies.py`): it takes the generated sheets, cuts the grids, strips the flat white background to transparency by flooding in from the corners (so an interior white like an eye highlight survives), trims to content, and writes the PNGs listed above into `src/web/public/sprites/hopper/`. Terrain tiles keep their background and are cropped inward to drop the sheet's gutter. Two cut details worth knowing: the vehicle cells do not fill their grid rows, so an even 2x4 cut catches a sliver of the truck below inside each car cell; the script keeps only the **largest connected opaque blob** per cell to drop that stray. And the log is trimmed with **zero margin** (unlike the other sprites' small pad) so its timber reaches the block edges when the renderer stretches it.

In `GameRoom.tsx` the images load once into a module-level cache (survives remounts). `img(name)` returns a sprite only once it has finished loading, and every draw site calls it with a procedural fallback: `blitFit` renders the sprite (aspect-preserving, mirrored for left-moving lanes, rotated for the frog's facing), else the original `drawCar` / `drawLog` / `drawFrog` / lane fill runs. So a missing or still-loading PNG degrades to the drawn shape and the board never blanks. Re-running `make_hopper.py` refreshes the art with no code change.

### Asset generation prompts

If the art is generated instead of sourced, these prompts follow the same method the Totem Crawler locked in (its [design brief Project Logs](../TotemAppInteractiveDungeon.md) are the reference). The method, learned the hard way on the crawler:

- **Lock the style once, repeat it verbatim** in every prompt so the pieces match. Hopper's locked style: *flat vector art, bold uniform dark outlines, flat colour fill, light cel-shading, no gradients, bright and clean storybook-arcade (NOT the gritty metal of the crawler robots).*
- **Lock the camera.** Movable pieces (frog, vehicles, log) use a **three-quarter top-down view, camera about 30 degrees above the board**, so each piece has a readable top and a sliver of side. Terrain tiles (grass, road, water, hedge) are **flat straight-down (90 degrees)** so they tile seamlessly.
- **A hard anti-text preamble.** The model loves to add captions, grids and panel borders; forbid them explicitly or the cut script slices through them.
- **Feed the exact hex palette** (below) so a generated sprite drops onto the drawn board with no colour clash.
- **Generate a concept set of 9 first** for the one piece whose look matters most (the frog): a 3x3 of variations on white, pick one, then lock it into the final prompts.
- **One sheet per asset group, cut by `scripts/make_tiles.py`** (the generic R x C grid cutter the crawler uses), written to `src/web/public/sprites/hopper/`. Each cell must be the same size, cleanly separated by plain white, so a strict grid cuts without bleed.

Palette (from `COL` in `GameRoom.tsx`), paste into every prompt: grass `#3a7d3a` / darker grass `#347134`; road `#30323a` with lane-line `#6a6d78`; water `#2a5fae`; cars `#e45b5b` red, `#e0a53c` amber, `#c7569e` magenta, `#5aa9e0` blue; log `#7a4a24`; hedge `#143014` on `#1d3d1d`; open slot `#9fe0a0`; frog `#7ddb4a` with dark `#3f7a24`.

> [!tip] Frog, concept step (pick 1 of 9)
> Output ONLY artwork. No text, letters, words, labels, captions or numbers anywhere. No grid, gridlines, panel borders, frames, boxes or dividing lines: the 9 drawings sit on ONE plain white background separated only by empty white space.
>
> LAYOUT: a SQUARE image, a strict even 3x3 grid of 9 equal cells, cuttable into 9 equal squares. Do NOT let a drawing spill across a cell boundary.
>
> CAMERA (most important): a FLAT TOP-DOWN BIRD'S-EYE view, camera directly ABOVE looking straight DOWN at the frog's BACK, like a board-game token. You see the BACK and the TOP of the head only. Do NOT draw a side profile, a three-quarter view, a face in profile, a belly or any side silhouette.
>
> 9 variations of the SAME subject: a small cute cartoon FROG from directly above, SYMMETRICAL left-to-right, HEAD pointing UP. Bright green back `#7ddb4a` with darker green `#3f7a24` spine markings, TWO eyes bulging on top of the head near the top, all FOUR legs splayed outward and visible. Vary the silhouette, eye style and leg splay between the 9 cells so I can pick one.
>
> STYLE: flat vector art, bold uniform dark outlines, flat colour fill, light cel-shading, no gradients. Each frog ~85% of its cell, centred, on plain white, no ground, no drop shadow.

> [!tip] Frog, final sprite (2 frames)
> Output ONLY artwork. No text, letters, words, labels, captions or numbers anywhere. No grid, gridlines, panel borders, frames, boxes or dividing lines: the two frames sit on ONE plain white background separated only by empty white space.
>
> LAYOUT: a wide landscape image, EXACTLY 1 row of 2 equal cells, both frames the same scale, cuttable into 2 equal tiles.
>
> CAMERA (most important): a FLAT TOP-DOWN BIRD'S-EYE view, the camera directly ABOVE the frog looking straight DOWN at its BACK, like a token on a board game. You see the frog's BACK and the TOP of its head only. Do NOT draw a side profile, do NOT draw a three-quarter view, do NOT show the face in profile, a belly, a horizon or any side silhouette.
>
> SUBJECT LOCK: both frames are the EXACT SAME frog, seen from directly above, SYMMETRICAL left-to-right, HEAD pointing UP toward the top of the image. Bright leaf-green `#7ddb4a` back with darker green `#3f7a24` stripe markings down the spine, a paler green edge, and TWO eyes bulging on top of the head near the top, both visible as small domes. All FOUR legs splayed outward around the body and visible (two front legs near the head, two long folded hind legs at the back). Keep colours, markings, proportions and the two eyes identical in both frames.
>
> Frame 1 (idle): the frog crouched compact, hind legs folded tight against the body, ready.
>
> Frame 2 (mid-hop): the SAME frog from directly above with its two hind legs kicked straight OUT behind it (toward the bottom of the image) and front legs reaching UP, body stretched, as it launches upward.
>
> STYLE: flat vector art, bold uniform dark outline, flat colour fill, light cel-shading, no gradients. Each frog ~85% of its cell, centred, on plain white, no ground, no drop shadow. (Only frame 1 is wired today; frame 2 is for a future hop animation. Top-down means the one sprite can be rotated for all four hop directions.)

> [!tip] Vehicles (4 cars + 4 trucks)
> Output ONLY artwork. No text, letters, numbers, labels, grid, gridlines, panel borders, frames or dividing lines: the vehicles sit on ONE plain white background separated only by empty white space.
>
> LAYOUT: a wide landscape image, EXACTLY 2 rows of 4 equal cells (8 cells total), every vehicle the same scale, cuttable into 8 equal tiles.
>
> Three-quarter top-down view (camera about 30 degrees above), every vehicle pointing to the RIGHT (the game flips them for left-moving lanes). TOP ROW: four CARS, one each in red `#e45b5b`, amber `#e0a53c`, magenta `#c7569e`, blue `#5aa9e0`, with a pale windshield and small headlights on the front (right) edge. BOTTOM ROW: four longer TRUCKS / lorries in the same four colours, about 1.8x the length of the cars, same top-down angle. All vehicles clean and chunky, readable as a single solid shape at small size.
>
> STYLE: flat vector art, bold uniform dark outlines, flat colour fill, light cel-shading, no gradients. Each vehicle ~85% of its cell, centred, on plain white, no ground, no drop shadow.

> [!tip] Log (water obstacle, tileable)
> Output ONLY artwork, no text/numbers/grid/borders/frames, on ONE plain white background.
>
> A single floating wooden LOG seen three-quarter top-down (camera about 30 degrees above), lying horizontally, long and chunky. Warm brown bark `#7a4a24` with slightly darker cut ends showing the ring grain. The MIDDLE section must be horizontally repeatable (seamless left-to-right so several can tile into one longer log), with the rounded end caps as the only distinct feature. One log only, centred, ~90% of the image width.
>
> STYLE: flat vector art, bold dark outlines, flat colour fill, light cel-shading, no gradients, on plain white, no water, no ground, no drop shadow.

> [!tip] Terrain tiles (grass, road, water, hedge)
> Output ONLY artwork. No text, numbers, labels, grid, gridlines, panel borders, frames or dividing lines: the 4 tiles sit on ONE plain white background separated only by empty white space.
>
> LAYOUT: EXACTLY 1 row of 4 equal SQUARE cells, cuttable into 4 equal tiles. Each tile is a FLAT straight-down (90 degree top-down) terrain texture that TILES SEAMLESSLY on all four edges (edges must wrap: top matches bottom, left matches right).
>
> Tile 1: grass, flat mid-green `#3a7d3a` with subtle darker `#347134` blades, cheerful and clean. Tile 2: asphalt road, dark grey `#30323a` with a single dashed lane-line `#6a6d78` running horizontally across the middle. Tile 3: calm river water, blue `#2a5fae` with faint lighter ripples, flat. Tile 4: a dense dark-green HEDGE wall `#143014` on `#1d3d1d`, the impassable top border.
>
> STYLE: flat vector art, flat colour fill, light cel-shading, no gradients, no outline on the terrain squares (they butt against each other), seamless, on plain white between cells.

> [!tip] Home slot marker
> Output ONLY artwork, no text/numbers/grid/borders, on ONE plain white background.
>
> A single HOME-SLOT marker drawn flat top-down: an open bright-green `#9fe0a0` lily-pad-style landing spot, roughly circular, that sits in a gap in the dark hedge to show "land here". Clean, simple, readable at small size, centred, ~80% of the image.
>
> STYLE: flat vector art, bold dark outline, flat colour fill, light cel-shading, no gradients, on plain white, no drop shadow.

After generating, cut each sheet with `scripts/make_tiles.py SHEET --rows R --cols C --out sprites/hopper` (vehicles `--rows 2 --cols 4`, terrain `--rows 1 --cols 4`, frog `--rows 1 --cols 2`; the single log and slot need no cut). Then wire each PNG into `drawCar` / `drawLog` / `drawFrog` and the lane fills as described above. Keep the generated hex palette matching `COL`, or update `COL` to match the art, so any still-drawn element stays consistent.

## Controls and client wiring

- **Hop (desktop):** arrow keys or WASD, one cell per keypress. Forward is up.
- **Hop (touch):** tap the board in the direction you want to go, judged relative to the frog's current on-screen position (not the canvas centre, which matters because the camera scrolls the frog off-centre). The dominant axis of the tap wins.
- **F3 debug overlay** (`HopperDebug`, parallels Bomberman's `NetHud` and the crawler's debug): toggled with F3 (or `?stats=1`) in any phase, including the lobby before a round starts. It shows the shared room state (phase, `gen`, connection, the race scoreboard) plus the **local client sim** the server never sees (level, `fx`/row, lives, score, homes, time left, alive/dead/finished). It samples a few times a second, not every frame.
- **Shared wiring** like every turn game: a route in `App.tsx`, a card in `GamesPage.tsx`, a `rules.ts` entry, i18n keys in it/en/nl, and CSS in `styles.css`. The room uses the shared `useRoom<HopWire>` transport, `RoomBar`, local-multiplayer seats, and the games "report a problem" button.

## Security

| Design decision | Risk | Mitigation |
| --- | --- | --- |
| Simulation and scoring run client-side; the browser is authoritative over its own progress. | A modified client can report any score; Hopper is not cheat-resistant. | Accepted for a no-stakes party game, and stated plainly here. The server still owns round lifecycle, who may `start` (host only), and when the round is over, so a client cannot force others into a round or forge another seat's line. A competitive variant would re-add server-side simulation or plausibility checks on reported progress. |
| Progress frames are accepted only during the `play` phase and only for the sender's own seat. | A client replays or forges progress for another seat, or injects score in the lobby. | The relay looks up the sender's own `hopPlayer` and ignores `progress` outside `play`; a seat can only move its own line, never another's. |
| `gen` reseeds a deterministic board the client rebuilds locally. | A desynced or stale client renders a board that disagrees with its own collision. | Collision and rendering read the one obstacle function in `levels.ts`, so a client is always self-consistent; a stale `gen` only means that client is a round behind, corrected on the next `state`. |

## Roadmap

- Sprite polish: extra frog frames (a splash/squash on death), a sitting-on-log pose, or per-lane vehicle variety; all are added by regenerating a sheet and re-running `make_hopper.py`, no code change.
- Optional server-side plausibility checks on reported progress, if Hopper ever wants a scoreboard that matters.

## Changelog

### 0.32.0 (2026-11-07)
- **FIX:** a dead player is no longer left perpetually "watching" when the remaining racers have all dropped. The spectator state cross-references the roster's `gone` flag and the round phase, instead of only each racer's `dead`/`fin`.
- **ENHANCEMENT:** the game-over, spectator and tap-hint strings are now translated (it/en/nl) via new i18n keys (`hopGameOver`, `hopWatchingRace`, `hopTapHint`), and the Disconnected banner uses the shared `gameDisconnected` key.
- **CHORE:** the render-state literal is built by a single `initialRender()` factory used at both init and the gen-reseed reset, so the two copies cannot drift. The client guards `v.race` with `?? []` on every read (defence against a `null` list frame).

### 0.31.1 (2026-11-07)
- **FEATURE:** mobile controls and zoom. Touch devices tap a direction to hop (relative to the frog's on-screen position); the arrow d-pad is removed. The board zooms in on small screens (tiles clamped to a minimum) and the camera follows the frog on both axes; the mobile canvas takes a taller 4/5 aspect.
- **FEATURE:** F3 debug/stats overlay (`HopperDebug`), available in the lobby and in play: shared room state plus the local sim the server never sees.
- **CHANGE:** clearer game-over. A solo player out of lives sees "Game over" + a Play again button rather than the spectator copy, which is now shown only while someone else is still racing.
- **FIX:** Play again could be dropped when the restart raced ahead of the player's own "dead" progress; the server now ends a solo/last-player round on a host restart and reseeds (two new tests).
- **FIX:** car sprites no longer show a sliver of the truck below (largest-connected-blob cut), and a frog on the end of a long log is on timber, not water (the log is stretched to its block and cut with no margin).

### 0.31.0 (2026-11-06)
- **FEATURE:** generated top-down sprite art (frog, 4 cars + 4 trucks, grass/road/water/hedge tiles, log, home slot), cut by `scripts/make_hopper.py` into `sprites/hopper/` and blitted by the renderer with the procedural shapes kept as a per-asset fallback. The sourcing research and the exact generation prompts are recorded above.
- **FEATURE:** frog hop animation (leap frame + bounce arc + facing rotation).
- **CHANGE:** Frogger-style camera: fill-width zoom with a vertical follow that scrolls up the level, instead of fitting the whole board at once.

### 0.30.2 (2026-11-04)
- **CHANGE:** moved the simulation entirely client-side (`sim.ts` + `levels.ts`); the server (`hopper.go`) became a lobby plus scoreboard relay driven by a `gen` counter and reported `progress`. Removes the input lag of the old 30Hz server-authoritative version over the WAF. Added `sim.test.ts` and rewrote `hopper_test.go` for the relay.
- Documented the art decision: the board is procedural canvas art because no single permissively-licensed kit covers a full Frogger board; sprites are a deferred optional follow-up.

### 0.30.0 (earlier)
- Hopper added to the games suite (then server-authoritative).

## References

- [[TotemApp-IT-Games]] — the shared multiplayer engine, the `Game`/`Outbox` interfaces, and the full game catalog.
- [[TotemApp-IT]] — the whole system.
- CC0 asset sources evaluated: [Frogger Assets](https://opengameart.org/content/frogger-assets), [Flopper sprites](https://opengameart.org/content/flopper-frogger-sprites), [Kenney Roguelike Modern City](https://kenney.nl/assets/roguelike-modern-city), [Kenney Platformer Pixel](https://kenney.nl/assets/platformer-art-pixel).
