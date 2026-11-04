import { useCallback, useEffect, useRef } from "react";
import { useTranslation } from "react-i18next";
import { RoomBar } from "../RoomBar";
import { WrongGameNotice } from "../WrongGameNotice";
import { useHopper } from "./net";
import { LEVELS, obstacleRects } from "./levels";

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

export function HopperRoom({ code, name, onLeave, seatKey = "" }: { code: string; name: string; onLeave: () => void; seatKey?: string }) {
  const { t } = useTranslation();
  const g = useHopper(code, name, seatKey);
  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const render = useRef({ fx: 0, row: 0, lvl: 0 });
  // Optimistic hop: move the frog locally the instant a key is pressed, then
  // reconcile when the authoritative snapshot catches up (removes the tick +
  // round-trip input delay). Only ever predicts the discrete hop, never hazards.
  const pred = useRef<{ fx: number; row: number; lvl: number; at: number } | null>(null);

  const doHop = useCallback(
    (dx: number, dy: number) => {
      g.send({ t: "input", dx, dy });
      const s = g.snap.current;
      if (!s?.me || s.ph !== "play" || !s.me.alive || s.me.fin || s.me.dead) return;
      const p = pred.current;
      const fresh = p && p.lvl === s.me.lvl && performance.now() - p.at < 400;
      const base = fresh ? p! : { fx: s.me.fx, row: s.me.row };
      const lv = LEVELS[s.me.lvl] ?? LEVELS[0];
      pred.current = {
        fx: Math.max(0, Math.min(lv.w - 1, base.fx + dx)),
        row: Math.max(0, Math.min(lv.lanes.length - 1, base.row + dy)),
        lvl: s.me.lvl,
        at: performance.now(),
      };
    },
    [g],
  );

  // --- input: hops are edge-triggered (one per physical keypress) ---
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
      if (e.repeat) return; // one hop per physical press
      doHop(dx, dy);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [doHop]);

  // --- render loop ---
  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) return;
    const ctx = canvas.getContext("2d");
    if (!ctx) return;
    let raf = 0;

    const draw = () => {
      raf = requestAnimationFrame(draw);
      const s = g.snap.current;
      const dpr = window.devicePixelRatio || 1;
      const cssW = canvas.clientWidth || 300;
      const cssH = canvas.clientHeight || 400;
      if (canvas.width !== Math.round(cssW * dpr) || canvas.height !== Math.round(cssH * dpr)) {
        canvas.width = Math.round(cssW * dpr);
        canvas.height = Math.round(cssH * dpr);
      }
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      ctx.clearRect(0, 0, cssW, cssH);
      if (!s || s.ph === "lobby" || !s.me) return;

      const lvl = LEVELS[s.me.lvl] ?? LEVELS[0];
      const rows = lvl.lanes.length;
      const tile = Math.min(cssW / lvl.w, cssH / rows);
      const boardW = tile * lvl.w;
      const boardH = tile * rows;
      const ox = (cssW - boardW) / 2;
      const oy = (cssH - boardH) / 2;
      // obstacle time: server tick + small extrapolation toward the real clock
      const extra = Math.min((performance.now() - g.recvAt.current) / 1000, 0.25);
      const tSec = s.k / (s.hz || 30) + extra;

      const rowY = (row: number) => oy + (rows - 1 - row) * tile; // row 0 at the bottom

      for (let r = 0; r < rows; r++) {
        const lane = lvl.lanes[r];
        const y = rowY(r);
        // lane background
        if (lane.kind === "safe") ctx.fillStyle = r % 2 ? COL.grass : COL.grassAlt;
        else if (lane.kind === "road") ctx.fillStyle = COL.road;
        else if (lane.kind === "water") ctx.fillStyle = COL.water;
        else ctx.fillStyle = COL.homeBg;
        ctx.fillRect(ox, y, boardW, tile);

        if (lane.kind === "safe") {
          ctx.fillStyle = "rgba(0,0,0,0.10)"; // scattered blades for texture
          for (let c = 0; c < lvl.w; c++) {
            const gx = ox + (c + 0.3) * tile, gy = y + tile * (0.35 + ((c * 7 + r * 3) % 5) / 12);
            ctx.fillRect(gx, gy, 2, 4);
            ctx.fillRect(gx + tile * 0.35, gy + 3, 2, 4);
          }
        } else if (lane.kind === "road") {
          ctx.strokeStyle = COL.roadLine; // dashed lane divider
          ctx.setLineDash([tile * 0.4, tile * 0.3]);
          ctx.lineWidth = 2;
          ctx.beginPath();
          ctx.moveTo(ox, y + tile / 2);
          ctx.lineTo(ox + boardW, y + tile / 2);
          ctx.stroke();
          ctx.setLineDash([]);
          for (const [cx, w] of obstacleRects(lane, tSec, lvl.w)) {
            drawCar(ctx, ox + cx * tile, y, w * tile, tile, COL.car[r % COL.car.length], lane.dir);
          }
        } else if (lane.kind === "water") {
          ctx.strokeStyle = "rgba(255,255,255,0.12)"; // ripples
          ctx.lineWidth = 1.5;
          for (let i = 0; i < 3; i++) {
            const ry = y + tile * (0.25 + i * 0.28);
            ctx.beginPath();
            ctx.moveTo(ox, ry);
            ctx.lineTo(ox + boardW, ry);
            ctx.stroke();
          }
          for (const [cx, w] of obstacleRects(lane, tSec, lvl.w)) {
            drawLog(ctx, ox + cx * tile, y, w * tile, tile);
          }
        } else if (lane.kind === "home") {
          for (let c = 0; c < lvl.w; c++) {
            const slot = lvl.homeCols.indexOf(c);
            const cxp = ox + (c + 0.5) * tile;
            const cyp = y + tile * 0.5;
            if (slot >= 0) {
              // lily pad; a seated frog once the slot is filled
              ctx.fillStyle = "#2f6b2f";
              ctx.beginPath();
              ctx.arc(cxp, cyp, tile * 0.38, 0, Math.PI * 2);
              ctx.fill();
              if (s.me.homes[slot]) drawFrog(ctx, ox + c * tile, y, tile, 0.82);
            }
          }
        }
      }

      // frog: use the optimistic prediction until the server catches up, then
      // fall back to the authoritative position; smooth either way.
      let tfx = s.me.fx,
        trow = s.me.row;
      const p = pred.current;
      if (p && p.lvl === s.me.lvl && s.me.alive && performance.now() - p.at < 600) {
        if (s.me.row === p.row && Math.abs(s.me.fx - p.fx) < 0.6) pred.current = null; // caught up
        else {
          tfx = p.fx;
          trow = p.row;
        }
      }
      const R = render.current;
      if (R.lvl !== s.me.lvl) {
        R.fx = tfx;
        R.row = trow;
        R.lvl = s.me.lvl;
      }
      R.fx += (tfx - R.fx) * 0.35;
      R.row += (trow - R.row) * 0.4;
      if (s.me.alive) {
        drawFrog(ctx, ox + R.fx * tile, oy + (rows - 1 - R.row) * tile, tile, 1);
      }
    };
    raf = requestAnimationFrame(draw);
    return () => cancelAnimationFrame(raf);
  }, [g]);

  const bar = <RoomBar code={code} title={t("gameHopper")} infoSlug="hopper" gameSlug="hopper" onLeave={onLeave} />;
  if (g.game && g.game !== "hopper") {
    return <div className="game-room">{bar}<WrongGameNotice actual={g.game} code={code} onLeave={onLeave} /></div>;
  }

  const hud = g.hud;
  const isHost = g.you >= 0 && g.you === g.host;
  const lvl = LEVELS[hud?.lvl ?? 0] ?? LEVELS[0];

  return (
    <div className="game-room hop-room">
      {bar}
      {hud && hud.ph === "play" && (
        <div className="hop-hud panel">
          <span>🏁 Lvl {hud.lvl + 1}/{LEVELS.length} · {lvl.name}</span>
          <span>🏠 {hud.homes.filter(Boolean).length}/{hud.homes.length}</span>
          <span>{"❤".repeat(Math.max(0, hud.lives))}</span>
          <span>⭐ {hud.score}</span>
          <span className="hop-timer"><span style={{ width: `${Math.min(100, (hud.tl / lvl.timeSec) * 100)}%` }} /></span>
        </div>
      )}

      <div className="hop-stage">
        <canvas ref={canvasRef} className="game-canvas hop-canvas" />
        {hud && hud.ph === "play" && <RaceBoard g={g} />}
      </div>

      {/* overlays */}
      {hud?.ph === "lobby" && (
        <div className="game-overlay">
          <div className="panel">
            <p className="muted-note">Cross the road and river to fill all the home slots. Arrow keys / WASD to hop.</p>
            {isHost ? (
              <button className="game-btn" onClick={() => g.send({ t: "start" })}>Start</button>
            ) : (
              <p className="muted-note">{t("gameHostStarts")}</p>
            )}
          </div>
        </div>
      )}
      {hud?.ph === "play" && hud.dead && (
        <div className="game-overlay"><div className="panel"><h3>Out of lives</h3><p className="muted-note">Watching the rest of the race…</p></div></div>
      )}
      {hud?.ph === "play" && hud.fin && (
        <div className="game-overlay"><div className="panel"><h3>🏆 All levels cleared!</h3><p className="muted-note">Score {hud.score}. Waiting for the others…</p></div></div>
      )}
      {hud?.ph === "over" && (
        <div className="game-overlay">
          <div className="panel">
            <h3>Final standings</h3>
            <ol className="hop-standings">
              {[...hud.race].sort((a, b) => b.score - a.score).map((r) => (
                <li key={r.s} className={r.s === hud.win ? "win" : ""}>
                  {r.n} — ⭐ {r.score} {r.fin ? "🏁" : `Lv${r.lvl + 1}`} {r.dead ? "💀" : ""}
                </li>
              ))}
            </ol>
            {isHost && <button className="game-btn" onClick={() => g.send({ t: "restart" })}>{t("gameNextRound")}</button>}
          </div>
        </div>
      )}

      {/* touch d-pad */}
      <div className="game-pad hop-pad">
        <button className="game-dpad up" onPointerDown={() => doHop(0, 1)}>▲</button>
        <button className="game-dpad left" onPointerDown={() => doHop(-1, 0)}>◀</button>
        <button className="game-dpad right" onPointerDown={() => doHop(1, 0)}>▶</button>
        <button className="game-dpad down" onPointerDown={() => doHop(0, -1)}>▼</button>
      </div>
    </div>
  );
}

function RaceBoard({ g }: { g: ReturnType<typeof useHopper> }) {
  const race = g.hud?.race ?? [];
  return (
    <div className="hop-race panel">
      <h4>Race</h4>
      <ul>
        {race.map((r) => (
          <li key={r.s} className={r.s === g.you ? "you" : ""}>
            <span className="hop-race-name">{r.n}{r.s === g.you ? " (you)" : ""}</span>
            <span className="hop-race-stat">{r.fin ? "🏁" : `Lv${r.lvl + 1}·${r.h}`} {r.dead ? "💀" : ""} ⭐{r.score}</span>
          </li>
        ))}
      </ul>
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
    // eye bumps toward the top (travel direction is up)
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
