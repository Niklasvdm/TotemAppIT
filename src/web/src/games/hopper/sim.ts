// The Hopper simulation, run entirely client-side. Each player crosses their own
// deterministic board, so there is no reason to round-trip hops to the server:
// this steps the local frog in real time (dt seconds), reads the cell it is on,
// and applies the same rules the old Go server did (ride or drown on water, get
// hit on a road, score on a home slot, lose a life on timeout). The server only
// collects the progress this produces for the shared scoreboard.

import { LEVELS, obstacleAt } from "./levels";

export const HOP_START_LIVES = 3;
const FWD_POINTS = 10; // per new furthest row reached this crossing
const HOME_POINTS = 50; // per home slot filled
const LEVEL_BONUS = 200; // clearing every home slot on a level
const RESPAWN_SEC = 0.5; // delay between death and respawn
const HOME_SNAP = 0.6; // how close to a slot centre counts as landing on it
const MAX_DT = 0.1; // clamp a long frame gap (tab was backgrounded) so nothing teleports

export interface Sim {
  level: number;
  fx: number; // column (fractional while riding a log)
  row: number;
  bestRow: number;
  lives: number;
  score: number;
  homes: boolean[];
  homesDone: number;
  alive: boolean;
  respawn: number; // seconds until respawn while !alive
  timeLeft: number; // seconds left this life
  finished: boolean;
  dead: boolean;
  t: number; // elapsed seconds (the obstacle clock)
}

export function newSim(): Sim {
  const s: Sim = {
    level: 0, fx: 0, row: 0, bestRow: 0,
    lives: HOP_START_LIVES, score: 0, homes: [], homesDone: 0,
    alive: false, respawn: 0, timeLeft: 0, finished: false, dead: false, t: 0,
  };
  enterLevel(s, 0);
  return s;
}

function enterLevel(s: Sim, idx: number) {
  s.level = idx;
  const lv = LEVELS[idx];
  s.homes = new Array(lv.homeCols.length).fill(false);
  s.homesDone = 0;
  spawn(s);
}

function spawn(s: Sim) {
  const lv = LEVELS[s.level];
  s.row = 0;
  s.fx = Math.floor(lv.w / 2);
  s.bestRow = 0;
  s.alive = true;
  s.respawn = 0;
  s.timeLeft = lv.timeSec;
}

function loseLife(s: Sim) {
  s.lives -= 1;
  s.alive = false;
  if (s.lives <= 0) {
    s.dead = true;
    return;
  }
  s.respawn = RESPAWN_SEC;
}

function advance(s: Sim) {
  if (s.level + 1 >= LEVELS.length) {
    s.finished = true;
    s.alive = false;
    return;
  }
  enterLevel(s, s.level + 1);
}

// hop moves the frog one cell (dy = +1 is forward, toward the home row) and
// scores new forward progress. The landing cell is judged on the next step.
export function hop(s: Sim, dx: number, dy: number) {
  if (!s.alive || s.finished || s.dead) return;
  const lv = LEVELS[s.level];
  s.row = Math.max(0, Math.min(lv.lanes.length - 1, s.row + dy));
  s.fx = Math.max(0, Math.min(lv.w - 1, s.fx + dx));
  if (s.row > s.bestRow) {
    s.score += (s.row - s.bestRow) * FWD_POINTS;
    s.bestRow = s.row;
  }
}

// step advances the sim by dt seconds and resolves the current cell.
export function step(s: Sim, dt: number) {
  if (s.finished || s.dead) return;
  if (dt > MAX_DT) dt = MAX_DT;
  if (dt < 0) dt = 0;
  s.t += dt;
  if (!s.alive) {
    s.respawn -= dt;
    if (s.respawn <= 0) spawn(s);
    return;
  }
  s.timeLeft -= dt;
  if (s.timeLeft <= 0) {
    s.timeLeft = 0;
    loseLife(s);
    return;
  }
  resolve(s, dt);
}

function resolve(s: Sim, dt: number) {
  const lv = LEVELS[s.level];
  const lane = lv.lanes[s.row];
  const center = s.fx + 0.5;
  switch (lane.kind) {
    case "home": {
      let best = -1,
        bestD = HOME_SNAP;
      for (let i = 0; i < lv.homeCols.length; i++) {
        const d = Math.abs(s.fx - lv.homeCols[i]);
        if (!s.homes[i] && d <= bestD) {
          best = i;
          bestD = d;
        }
      }
      if (best >= 0) {
        s.fx = lv.homeCols[best];
        s.homes[best] = true;
        s.homesDone += 1;
        s.score += HOME_POINTS;
        if (s.homesDone === lv.homeCols.length) {
          s.score += LEVEL_BONUS + Math.floor(s.timeLeft) * 2; // level + time bonus
          advance(s);
        } else {
          spawn(s); // next frog, home progress kept
        }
        return;
      }
      loseLife(s); // landed on the hedge, not an open slot
      break;
    }
    case "water": {
      if (obstacleAt(lane, s.t, center)) {
        s.fx += lane.dir * lane.speed * dt; // ride the log
        if (s.fx < 0 || s.fx > lv.w - 1) loseLife(s); // carried off the edge
      } else {
        loseLife(s); // drowned
      }
      break;
    }
    case "road": {
      if (obstacleAt(lane, s.t, center)) loseLife(s); // hit by traffic
      break;
    }
  }
}
