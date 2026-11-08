import { type MutableRefObject, type PointerEvent as RPointerEvent, useCallback, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { RoomBar } from "../RoomBar";
import { useStatsFlag } from "../bomberman/NetHud";
import { WrongGameNotice } from "../WrongGameNotice";
import { type Room, useRoom } from "../useRoom";
import { LEVELS, obstacleRects } from "./levels";
import { newSim, hop, step, type Sim } from "./sim";
import type { HopWire } from "./types";

const COL = {
  grass: "#3a7d3a",
  grassAlt: "#347134",
  road: "#30323a",
  roadLine: "#6a6d78",
  water: "#2a5fae",
  car: ["#e45b5b", "#e0a53c", "#c7569e", "#5aa9e0"],
  log: "#7a4a24",
  homeBg: "#1d3d1d",
  hedge: "#143014",
  slot: "#9fe0a0",
  frog: "#7ddb4a",
  frogDark: "#3f7a24",
};

const HOP_MS = 150; // length of the frog's hop animation (frame swap + bounce arc)

// Sprite sheets are cut by scripts/make_hopper.py into /sprites/hopper/*.png. They
// are loaded once (module-level cache, survives remounts); every draw falls back to
// the procedural shape below while an image is still loading or missing.
const HOP_ASSETS = [
  "frog-idle", "frog-hop", "log", "slot", "grass", "road", "water", "hedge",
  "car-0", "car-1", "car-2", "car-3", "truck-0", "truck-1", "truck-2", "truck-3",
] as const;
const hopImg: Record<string, HTMLImageElement> = {};
let hopImgInit = false;
function loadHopAssets() {
  if (hopImgInit || typeof Image === "undefined") return;
  hopImgInit = true;
  for (const n of HOP_ASSETS) {
    const im = new Image();
    im.src = `/sprites/hopper/${n}.png`;
    hopImg[n] = im;
  }
}
function img(n: string): HTMLImageElement | null {
  const i = hopImg[n];
  return i && i.complete && i.naturalWidth > 0 ? i : null;
}
// blitFit draws an image centred in the (x,y,w,h) box, preserving aspect (so a car
// never squishes), optionally mirrored (for left-moving lanes) and rotated (frog facing).
function blitFit(ctx: CanvasRenderingContext2D, im: HTMLImageElement, x: number, y: number, w: number, h: number, flipX = false, rot = 0) {
  const ar = im.naturalWidth / im.naturalHeight;
  let dw = w, dh = h;
  if (w / h > ar) dw = h * ar;
  else dh = w / ar;
  ctx.save();
  ctx.translate(x + w / 2, y + h / 2);
  if (rot) ctx.rotate(rot);
  if (flipX) ctx.scale(-1, 1);
  ctx.drawImage(im, -dw / 2, -dh / 2, dw, dh);
  ctx.restore();
}

// initialRender is the zeroed render-state the loop starts from: the frog's eased screen
// position, the camera, and the hop-animation clock. It lives in one place so the init
// value and the per-round reset (on a fresh gen) can never drift apart.
function initialRender() {
  return { fx: 0, row: 0, lvl: 0, cam: 0, camX: 0, hopStart: 0, faceRot: 0, sx: 0, sy: 0 };
}

// progressSig is the small, discrete slice we report to the server; we only send
// when it changes (plus a slow heartbeat), never per frame.
function progressSig(s: Sim): string {
  return `${s.level}|${s.homesDone}|${s.score}|${s.lives}|${s.finished ? 1 : 0}|${s.dead ? 1 : 0}`;
}

export function HopperRoom({ code, name, onLeave, seatKey = "" }: { code: string; name: string; onLeave: () => void; seatKey?: string }) {
  const { t } = useTranslation();
  const g = useRoom<HopWire>(code, name, "", seatKey);
  const showStats = useStatsFlag(); // F3 toggles a debug overlay (like Bomberman / the crawler)
  const canvasRef = useRef<HTMLCanvasElement | null>(null);

  // The local, authoritative-for-this-player simulation. The render loop reads
  // live game state through refs so it never needs to be torn down and rebuilt.
  const sim = useRef<Sim>(newSim());
  // sx/sy: the frog's last on-screen centre in CSS px, so tap-to-move is judged relative
  // to where the frog actually is (the camera scrolls it off the canvas centre).
  const render = useRef(initialRender());
  const genSeen = useRef(-1);
  const sentSig = useRef("");
  const sentAt = useRef(0);
  const lastFrame = useRef(0);
  const view = useRef<HopWire | null>(null);
  view.current = g.view;
  const send = g.send;

  const report = useCallback(
    (s: Sim, force = false) => {
      const sig = progressSig(s);
      const now = performance.now();
      if (!force && sig === sentSig.current && now - sentAt.current < 1000) return;
      sentSig.current = sig;
      sentAt.current = now;
      send({ t: "progress", lvl: s.level, h: s.homesDone, score: s.score, lives: s.lives, fin: s.finished, dead: s.dead });
    },
    [send],
  );

  const doHop = useCallback((dx: number, dy: number) => {
    const v = view.current;
    if (!v || v.ph !== "play") return;
    const s = sim.current;
    if (!s.alive || s.finished || s.dead) return;
    hop(s, dx, dy);
    // kick off the hop animation: face the travel direction (sprite faces up at rot 0).
    const R = render.current;
    R.hopStart = performance.now();
    R.faceRot = dx > 0 ? Math.PI / 2 : dx < 0 ? -Math.PI / 2 : dy < 0 ? Math.PI : 0;
  }, []);

  // Tap-to-move: tapping above/below/left/right of the board's centre hops that way.
  const onCanvasTap = useCallback((e: RPointerEvent<HTMLCanvasElement>) => {
    const v = view.current;
    if (!v || v.ph !== "play") return;
    const r = e.currentTarget.getBoundingClientRect();
    const R = render.current;
    // relative to the frog's on-screen position (not the canvas centre: the camera
    // scrolls the frog away from it, so "above the frog" must track where it is drawn).
    const x = e.clientX - r.left - R.sx;
    const y = e.clientY - r.top - R.sy;
    if (Math.abs(x) >= Math.abs(y)) doHop(x > 0 ? 1 : -1, 0);
    else doHop(0, y < 0 ? 1 : -1); // tap above the frog = hop up (toward home)
  }, [doHop]);

  // --- input: one hop per physical keypress -----------------------------------
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      let dx = 0,
        dy = 0;
      switch (e.code) {
        case "ArrowUp": case "KeyW": dy = 1; break;
        case "ArrowDown": case "KeyS": dy = -1; break;
        case "ArrowLeft": case "KeyA": dx = -1; break;
        case "ArrowRight": case "KeyD": dx = 1; break;
        default: return;
      }
      e.preventDefault();
      if (e.repeat) return;
      doHop(dx, dy);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [doHop]);

  // The canvas is only in the DOM once we have a view (not while connecting / on
  // the wrong game / closed). The render loop must (re)start when it mounts, so
  // the effect is keyed on that, not just on mount.
  const boardShown = !!g.view && !(g.game && g.game !== "hopper") && g.status !== "closed";

  // --- the one render+sim loop ------------------------------------------------
  useEffect(() => {
    if (!boardShown) return;
    const canvas = canvasRef.current;
    if (!canvas) return;
    const ctx = canvas.getContext("2d");
    if (!ctx) return;
    loadHopAssets();
    let raf = 0;

    const frame = (now: number) => {
      raf = requestAnimationFrame(frame);
      const v = view.current;
      const dt = lastFrame.current ? (now - lastFrame.current) / 1000 : 0;
      lastFrame.current = now;
      const s = sim.current;

      if (v && v.ph === "play") {
        if (v.gen !== genSeen.current) {
          // a fresh round: reseed the local sim and push an initial progress line
          genSeen.current = v.gen;
          sim.current = newSim();
          sentSig.current = "";
          render.current = initialRender();
          report(sim.current, true);
        } else {
          const before = progressSig(s);
          step(s, dt);
          if (progressSig(s) !== before || performance.now() - sentAt.current > 1000) report(s);
        }
      }

      // draw
      const dpr = window.devicePixelRatio || 1;
      const cssW = canvas.clientWidth || 300;
      const cssH = canvas.clientHeight || 400;
      if (canvas.width !== Math.round(cssW * dpr) || canvas.height !== Math.round(cssH * dpr)) {
        canvas.width = Math.round(cssW * dpr);
        canvas.height = Math.round(cssH * dpr);
      }
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      ctx.clearRect(0, 0, cssW, cssH);
      if (!v || v.ph !== "play") return;

      const cur = sim.current;
      const lvl = LEVELS[cur.level] ?? LEVELS[0];
      const rows = lvl.lanes.length;
      // Frogger-style zoom: columns fill the full width, so a tile is bigger than it
      // would be if the whole board had to fit. Rows then overflow vertically and the
      // camera follows the frog up the board (see oy below).
      // Tile size: on a wide screen the whole board fits across (tile = width / cols); on a
      // phone that makes everything tiny, so clamp to a readable minimum and let the camera
      // pan both axes to follow the frog (Frogger-style zoomed window).
      const MIN_TILE = 44;
      const tile = Math.max(cssW / lvl.w, MIN_TILE);
      const boardW = tile * lvl.w;
      const boardH = tile * rows;
      const tSec = cur.t;

      // frog display position: eased toward the sim (handles hop glide + log drift).
      const R = render.current;
      if (R.lvl !== cur.level) {
        R.fx = cur.fx;
        R.row = cur.row;
        R.lvl = cur.level;
        R.cam = 0;
        R.camX = 0;
      }
      R.fx += (cur.fx - R.fx) * 0.4;
      R.row += (cur.row - R.row) * 0.45;

      // follow cameras: keep the frog ~58% down the view and horizontally centred, each
      // clamped to the board. An axis whose board already fits the view does not scroll.
      let camTarget = 0;
      if (boardH > cssH) {
        const frogWorldY = (rows - 1 - R.row) * tile; // top-origin y of the frog's row
        camTarget = Math.max(0, Math.min(boardH - cssH, frogWorldY - cssH * 0.58));
      }
      R.cam += (camTarget - R.cam) * 0.12;
      const oy = boardH > cssH ? -R.cam : (cssH - boardH) / 2;

      let camXTarget = 0;
      if (boardW > cssW) {
        const frogWorldX = R.fx * tile;
        camXTarget = Math.max(0, Math.min(boardW - cssW, frogWorldX + tile / 2 - cssW / 2));
      }
      R.camX += (camXTarget - R.camX) * 0.18;
      const ox = boardW > cssW ? -R.camX : (cssW - boardW) / 2;

      const rowY = (row: number) => oy + (rows - 1 - row) * tile; // row 0 at the bottom

      for (let r = 0; r < rows; r++) {
        const lane = lvl.lanes[r];
        const y = rowY(r);
        if (y > cssH || y + tile < 0) continue; // cull rows outside the camera window

        // terrain: blit the tile per column, else fall back to a flat fill + detail.
        const terr = lane.kind === "safe" ? "grass" : lane.kind === "road" ? "road" : lane.kind === "water" ? "water" : "hedge";
        const timg = img(terr);
        if (timg) {
          for (let c = 0; c < lvl.w; c++) ctx.drawImage(timg, ox + c * tile, y, tile + 0.5, tile + 0.5);
          if (lane.kind === "safe" && r % 2) {
            ctx.fillStyle = "rgba(0,0,0,0.08)"; // faint stripe so adjacent grass rows read apart
            ctx.fillRect(ox, y, boardW, tile);
          }
        } else {
          if (lane.kind === "safe") ctx.fillStyle = r % 2 ? COL.grass : COL.grassAlt;
          else if (lane.kind === "road") ctx.fillStyle = COL.road;
          else if (lane.kind === "water") ctx.fillStyle = COL.water;
          else ctx.fillStyle = COL.homeBg;
          ctx.fillRect(ox, y, boardW, tile);
          if (lane.kind === "safe") {
            ctx.fillStyle = "rgba(0,0,0,0.10)";
            for (let c = 0; c < lvl.w; c++) {
              const gx = ox + (c + 0.3) * tile, gy = y + tile * (0.35 + ((c * 7 + r * 3) % 5) / 12);
              ctx.fillRect(gx, gy, 2, 4);
              ctx.fillRect(gx + tile * 0.35, gy + 3, 2, 4);
            }
          } else if (lane.kind === "road") {
            ctx.strokeStyle = COL.roadLine;
            ctx.setLineDash([tile * 0.4, tile * 0.3]);
            ctx.lineWidth = 2;
            ctx.beginPath();
            ctx.moveTo(ox, y + tile / 2);
            ctx.lineTo(ox + boardW, y + tile / 2);
            ctx.stroke();
            ctx.setLineDash([]);
          } else if (lane.kind === "water") {
            ctx.strokeStyle = "rgba(255,255,255,0.12)";
            ctx.lineWidth = 1.5;
            for (let i = 0; i < 3; i++) {
              const ry = y + tile * (0.25 + i * 0.28);
              ctx.beginPath();
              ctx.moveTo(ox, ry);
              ctx.lineTo(ox + boardW, ry);
              ctx.stroke();
            }
          }
        }

        // obstacles + home slots
        if (lane.kind === "road") {
          const ci = r % COL.car.length;
          const padX = tile * 0.08, padY = tile * 0.12; // leave road visible around a vehicle
          for (const [cx, w] of obstacleRects(lane, tSec, lvl.w)) {
            const vimg = img(`${w >= 2 ? "truck" : "car"}-${ci}`);
            if (vimg) blitFit(ctx, vimg, ox + cx * tile + padX, y + padY, w * tile - 2 * padX, tile - 2 * padY, lane.dir < 0);
            else drawCar(ctx, ox + cx * tile, y, w * tile, tile, COL.car[ci], lane.dir);
          }
        } else if (lane.kind === "water") {
          const limg = img("log");
          for (const [cx, w] of obstacleRects(lane, tSec, lvl.w)) {
            // stretch the log across its whole logical block (it may be longer than the
            // sprite's aspect), so a frog riding an end cell is always on timber, not water.
            if (limg) ctx.drawImage(limg, ox + cx * tile, y + tile * 0.08, w * tile, tile * 0.84);
            else drawLog(ctx, ox + cx * tile, y, w * tile, tile);
          }
        } else if (lane.kind === "home") {
          const simg = img("slot");
          const fimg = img("frog-idle");
          for (let c = 0; c < lvl.w; c++) {
            const slot = lvl.homeCols.indexOf(c);
            if (slot < 0) continue;
            if (simg) blitFit(ctx, simg, ox + c * tile, y, tile, tile);
            else {
              ctx.fillStyle = "#2f6b2f";
              ctx.beginPath();
              ctx.arc(ox + (c + 0.5) * tile, y + tile * 0.5, tile * 0.38, 0, Math.PI * 2);
              ctx.fill();
            }
            if (cur.homes[slot]) {
              if (fimg) blitFit(ctx, fimg, ox + (c + 0.17) * tile, y + tile * 0.17, tile * 0.66, tile * 0.66);
              else drawFrog(ctx, ox + c * tile, y, tile, 0.82);
            }
          }
        }
      }

      // the player's frog: hop frame + bounce arc while a hop plays, else idle; rotated to face.
      if (cur.alive) {
        const prog = R.hopStart ? (performance.now() - R.hopStart) / HOP_MS : 1;
        const hopping = prog < 1;
        const bounce = hopping ? Math.sin(prog * Math.PI) * tile * 0.3 : 0;
        const fx = ox + R.fx * tile;
        const fy = rowY(R.row) - bounce;
        R.sx = fx + tile / 2; // frog screen centre for tap-to-move (bounce ignored for stability)
        R.sy = rowY(R.row) + tile / 2;
        const fimg = img(hopping ? "frog-hop" : "frog-idle");
        const fp = tile * 0.14; // frog a touch smaller than its cell
        if (fimg) blitFit(ctx, fimg, fx + fp, fy + fp, tile - 2 * fp, tile - 2 * fp, false, R.faceRot);
        else drawFrog(ctx, fx, rowY(R.row), tile, 1);
      }
    };
    lastFrame.current = 0; // reset dt baseline so the first frame after (re)mount is a no-op step
    raf = requestAnimationFrame(frame);
    return () => cancelAnimationFrame(raf);
  }, [report, boardShown]);

  const v = g.view;
  const bar = <RoomBar code={code} title={t("gameHopper")} infoSlug="hopper" gameSlug="hopper" onLeave={onLeave} />;
  if (g.game && g.game !== "hopper") {
    return <div className="game-room">{bar}<WrongGameNotice actual={g.game} code={code} onLeave={onLeave} /></div>;
  }
  if (g.status === "closed") {
    return <div className="game-room">{bar}<div className="panel game-notice"><h3>{t("gameDisconnected")}</h3><button className="game-btn" onClick={onLeave}>{t("gameBack")}</button></div></div>;
  }
  if (!v) {
    return <div className="game-room">{bar}<p className="muted-note" style={{ padding: "1rem" }}>{g.status === "reconnecting" ? "Reconnecting…" : t("loading")}</p></div>;
  }

  const isHost = g.you >= 0 && g.you === g.host;
  // The race table can arrive as JSON null (empty slice) — guard it once so the reads below
  // never hit .find/.some/.map on null (the recurring white-screen bug).
  const race = v.race ?? [];
  const me = race.find((r) => r.s === g.you);
  const lvl = LEVELS[me?.lvl ?? 0] ?? LEVELS[0];
  const s = sim.current;
  // Someone else still hopping? Only then is a dead player really spectating; solo
  // (or last to fall) gets a plain "game over" while the server flips the round to "over".
  // A seat whose socket dropped (gone in the roster) is NOT racing, even if its last race row
  // still shows it alive, so dying alongside only-gone opponents never strands you spectating.
  const gone = (seat: number) => !!g.roster.find((e) => e.s === seat)?.gone;
  const othersRacing = v.ph === "play" && race.some((r) => r.s !== g.you && !r.dead && !r.fin && !gone(r.s));

  return (
    <div className="game-room hop-room">
      {bar}
      {showStats && <HopperDebug g={g} v={v} sim={sim} />}
      {v.ph === "play" && (
        <div className="hop-hud panel">
          <span>🏁 Lvl {s.level + 1}/{LEVELS.length} · {lvl.name}</span>
          <span>🏠 {s.homes.filter(Boolean).length}/{s.homes.length}</span>
          <span>{"❤".repeat(Math.max(0, s.lives))}</span>
          <span>⭐ {s.score}</span>
          <span className="hop-timer"><span style={{ width: `${Math.min(100, (s.timeLeft / lvl.timeSec) * 100)}%` }} /></span>
        </div>
      )}

      <div className="hop-stage">
        <canvas ref={canvasRef} className="game-canvas hop-canvas" onPointerDown={onCanvasTap} />
        {v.ph === "play" && <RaceBoard race={race} you={g.you} />}
      </div>

      {/* overlays */}
      {v.ph === "lobby" && (
        <div className="game-overlay">
          <div className="panel">
            <p className="muted-note">Cross the road and river to fill all the home slots. Arrow keys / WASD to hop. Runs entirely on your device, so it stays smooth.</p>
            {isHost ? (
              <button className="game-btn" onClick={() => g.send({ t: "start" })}>Start</button>
            ) : (
              <p className="muted-note">{t("gameHostStarts")}</p>
            )}
          </div>
        </div>
      )}
      {v.ph === "play" && s.dead && (
        <div className="game-overlay"><div className="panel">
          <h3>Out of lives</h3>
          <p className="muted-note">{othersRacing ? t("hopWatchingRace") : t("hopGameOver", { score: s.score })}</p>
          {!othersRacing && isHost && (
            <button className="game-btn" onClick={() => g.send({ t: "restart" })}>{t("gamePlayAgain")}</button>
          )}
        </div></div>
      )}
      {v.ph === "play" && s.finished && (
        <div className="game-overlay"><div className="panel"><h3>🏆 All levels cleared!</h3><p className="muted-note">Score {s.score}. Waiting for the others…</p></div></div>
      )}
      {v.ph === "over" && (
        <div className="game-overlay">
          <div className="panel">
            <h3>Final standings</h3>
            <ol className="hop-standings">
              {[...race].sort((a, b) => b.score - a.score).map((r) => (
                <li key={r.s} className={r.s === v.win ? "win" : ""}>
                  {r.n} — ⭐ {r.score} {r.fin ? "🏁" : `Lv${r.lvl + 1}`} {r.dead ? "💀" : ""}
                </li>
              ))}
            </ol>
            {isHost && <button className="game-btn" onClick={() => g.send({ t: "restart" })}>{t("gamePlayAgain")}</button>}
          </div>
        </div>
      )}

      {v.ph === "play" && <p className="hop-taphint muted-note">{t("hopTapHint")}</p>}
    </div>
  );
}

function RaceBoard({ race, you }: { race: HopWire["race"]; you: number }) {
  return (
    <div className="hop-race panel">
      <h4>Race</h4>
      <ul>
        {race.map((r) => (
          <li key={r.s} className={r.s === you ? "you" : ""}>
            <span className="hop-race-name">{r.n}{r.s === you ? " (you)" : ""}</span>
            <span className="hop-race-stat">{r.fin ? "🏁" : `Lv${r.lvl + 1}·${r.h}`} {r.dead ? "💀" : ""} ⭐{r.score}</span>
          </li>
        ))}
      </ul>
    </div>
  );
}

// HopperDebug is the F3 overlay (parallels Bomberman's NetHud / the crawler's debug).
// It shows the shared room state (phase, gen, connection, the race table) plus the local
// client sim, which the server never sees. It samples a few times a second rather than
// every frame: the sim mutates outside React, and re-rendering at 60fps would be wasteful.
function HopperDebug({ g, v, sim }: { g: Room<HopWire>; v: HopWire; sim: MutableRefObject<Sim> }) {
  const [, redraw] = useState(0);
  useEffect(() => {
    const id = setInterval(() => redraw((n) => n + 1), 400);
    return () => clearInterval(id);
  }, []);
  const s = sim.current;
  const client = typeof __BUILD__ === "string" ? __BUILD__ : "dev";
  const lvl = LEVELS[s.level] ?? LEVELS[0];
  const stateTag = s.finished ? "finished" : s.dead ? "dead" : s.alive ? "alive" : "respawn";
  return (
    <div className="nethud cr-debug">
      <div className="nethud-title">hopper debug · phase {v.ph} · gen {v.gen}</div>
      <div className="nethud-row"><span>conn: {g.status}{g.retries > 0 ? ` (retry ${g.retries})` : ""}</span><span>seat {g.you} · host {g.host} · {g.roster.length} in room</span></div>
      <div className="nethud-row"><span>client</span><span>{client}</span></div>
      <div className="nethud-title">local sim ({lvl.name})</div>
      <div className="nethud-row"><span>Lv {s.level + 1}/{LEVELS.length} · {stateTag}</span><span>fx {s.fx.toFixed(2)} · row {s.row}/{lvl.lanes.length - 1}</span></div>
      <div className="nethud-row"><span>lives {s.lives} · score {s.score}</span><span>homes {s.homesDone}/{s.homes.length} · time {s.timeLeft.toFixed(1)}s</span></div>
      <div className="nethud-title">race (server scoreboard)</div>
      {(v.race ?? []).map((r) => (
        <div key={r.s} className="nethud-row">
          <span>#{r.s} {r.n}{r.s === g.you ? " (you)" : ""}{r.s === v.win && v.ph === "over" ? " 👑" : ""}</span>
          <span>Lv{r.lvl + 1}·{r.h} · ⭐{r.score} · ❤{r.lives}{r.fin ? " 🏁" : ""}{r.dead ? " 💀" : ""}</span>
        </div>
      ))}
      <div className="nethud-hint">F3 to hide</div>
    </div>
  );
}

// drawCar: an original top-down vehicle — body, windshield, wheels, headlights
// on the leading edge (by travel direction).
function drawCar(ctx: CanvasRenderingContext2D, x: number, y: number, w: number, h: number, color: string, dir: number) {
  const pad = Math.min(3, h * 0.12);
  ctx.fillStyle = "rgba(0,0,0,0.25)"; // wheels
  ctx.fillRect(x + w * 0.12, y + 1, w * 0.2, h - 2);
  ctx.fillRect(x + w * 0.68, y + 1, w * 0.2, h - 2);
  ctx.fillStyle = color;
  roundRect(ctx, x + 2, y + pad, w - 4, h - pad * 2, 5);
  ctx.fillStyle = "rgba(255,255,255,0.55)"; // windshield
  roundRect(ctx, x + w * (dir >= 0 ? 0.55 : 0.2), y + pad + 2, w * 0.25, h - pad * 2 - 4, 3);
  ctx.fillStyle = "#fff4c2"; // headlights on the leading edge
  const hx = dir >= 0 ? x + w - 5 : x + 2;
  ctx.fillRect(hx, y + pad + 1, 3, 3);
  ctx.fillRect(hx, y + h - pad - 4, 3, 3);
}

// drawLog: an original wooden log — rounded body, grain lines, darker ends.
function drawLog(ctx: CanvasRenderingContext2D, x: number, y: number, w: number, h: number) {
  ctx.fillStyle = "#7a4a24";
  roundRect(ctx, x + 1, y + 4, w - 2, h - 8, 6);
  ctx.strokeStyle = "rgba(0,0,0,0.22)"; // grain
  ctx.lineWidth = 1;
  for (let i = 1; i <= 2; i++) {
    const gy = y + 4 + ((h - 8) * i) / 3;
    ctx.beginPath();
    ctx.moveTo(x + 4, gy);
    ctx.lineTo(x + w - 4, gy);
    ctx.stroke();
  }
  ctx.fillStyle = "#5e3718"; // end caps
  ctx.beginPath();
  ctx.ellipse(x + 4, y + h / 2, 3, h * 0.32, 0, 0, Math.PI * 2);
  ctx.ellipse(x + w - 4, y + h / 2, 3, h * 0.32, 0, 0, Math.PI * 2);
  ctx.fill();
}

// drawFrog: an original frog character (not a trademarked one) — body, eyes,
// splayed legs. s scales it within the tile (used smaller for seated frogs).
function drawFrog(ctx: CanvasRenderingContext2D, x: number, y: number, tile: number, s: number) {
  const cx = x + tile / 2;
  const cy = y + tile / 2;
  const rad = tile * 0.34 * s;
  ctx.fillStyle = "#3f7a24"; // legs
  for (const [lx, ly] of [[-0.7, 0.6], [0.7, 0.6], [-0.7, -0.6], [0.7, -0.6]]) {
    ctx.beginPath();
    ctx.ellipse(cx + lx * rad, cy + ly * rad, rad * 0.35, rad * 0.35, 0, 0, Math.PI * 2);
    ctx.fill();
  }
  ctx.fillStyle = "#7ddb4a"; // body
  ctx.beginPath();
  ctx.ellipse(cx, cy, rad, rad * 0.95, 0, 0, Math.PI * 2);
  ctx.fill();
  for (const ex of [-0.42, 0.42]) {
    const eye = { x: cx + ex * rad, y: cy - rad * 0.55 };
    ctx.fillStyle = "#7ddb4a";
    ctx.beginPath();
    ctx.arc(eye.x, eye.y, rad * 0.3, 0, Math.PI * 2);
    ctx.fill();
    ctx.fillStyle = "#fff";
    ctx.beginPath();
    ctx.arc(eye.x, eye.y, rad * 0.18, 0, Math.PI * 2);
    ctx.fill();
    ctx.fillStyle = "#143";
    ctx.beginPath();
    ctx.arc(eye.x, eye.y, rad * 0.09, 0, Math.PI * 2);
    ctx.fill();
  }
}

function roundRect(ctx: CanvasRenderingContext2D, x: number, y: number, w: number, h: number, r: number) {
  const rr = Math.min(r, w / 2, h / 2);
  ctx.beginPath();
  ctx.moveTo(x + rr, y);
  ctx.arcTo(x + w, y, x + w, y + h, rr);
  ctx.arcTo(x + w, y + h, x, y + h, rr);
  ctx.arcTo(x, y + h, x, y, rr);
  ctx.arcTo(x, y, x + w, y, rr);
  ctx.closePath();
  ctx.fill();
}
