// Mirror of internal/game/hopper_levels.go. Obstacles are a pure function of
// (level, time), computed identically here (for rendering) and on the server
// (for collision), so the two stay in step. Keep both sides matching.

export type LaneKind = "safe" | "road" | "water" | "home";

export interface Lane {
  kind: LaneKind;
  dir: number; // -1 left, +1 right, 0 none
  speed: number; // cells/second
  block: number; // obstacle length in cells
  gap: number; // gap cells between obstacles
  offset: number; // phase
}

export interface Level {
  name: string;
  w: number;
  lanes: Lane[]; // index 0 = bottom start row; last = home row
  homeCols: number[];
  timeSec: number;
}

const safe = (): Lane => ({ kind: "safe", dir: 0, speed: 0, block: 0, gap: 0, offset: 0 });
const road = (dir: number, speed: number, block: number, gap: number, offset: number): Lane => ({ kind: "road", dir, speed, block, gap, offset });
const water = (dir: number, speed: number, block: number, gap: number, offset: number): Lane => ({ kind: "water", dir, speed, block, gap, offset });
const home = (): Lane => ({ kind: "home", dir: 0, speed: 0, block: 0, gap: 0, offset: 0 });

export const LEVELS: Level[] = [
  {
    name: "Backroad", w: 13, timeSec: 60, homeCols: [1, 4, 6, 8, 11],
    lanes: [safe(), road(1, 2.0, 1, 5, 0), road(-1, 2.5, 1, 6, 2), road(1, 3.0, 2, 6, 4), safe(), water(1, 2.0, 3, 3, 0), water(-1, 2.5, 3, 4, 2), water(1, 1.5, 4, 3, 5), home()],
  },
  {
    name: "Rush Hour", w: 13, timeSec: 55, homeCols: [1, 4, 6, 8, 11],
    lanes: [safe(), road(-1, 3.0, 1, 4, 0), road(1, 3.5, 2, 5, 2), road(-1, 4.0, 1, 4, 1), road(1, 2.5, 2, 6, 5), safe(), water(-1, 3.0, 3, 4, 0), water(1, 2.0, 2, 3, 3), water(-1, 3.5, 3, 4, 6), home()],
  },
  {
    name: "White Water", w: 15, timeSec: 55, homeCols: [1, 4, 7, 10, 13],
    lanes: [safe(), road(1, 3.5, 2, 5, 0), road(-1, 4.0, 1, 4, 3), safe(), water(1, 3.0, 2, 2, 0), water(-1, 3.5, 2, 3, 2), water(1, 4.0, 3, 3, 5), water(-1, 2.5, 2, 2, 1), home()],
  },
  {
    name: "Gridlock", w: 15, timeSec: 50, homeCols: [1, 4, 7, 10, 13],
    lanes: [safe(), road(-1, 4.5, 1, 3, 0), road(1, 4.0, 2, 4, 2), road(-1, 5.0, 1, 3, 1), road(1, 3.5, 2, 4, 4), safe(), water(1, 4.0, 2, 2, 0), water(-1, 4.5, 2, 3, 3), water(1, 3.0, 3, 2, 6), home()],
  },
  {
    name: "The Rapids", w: 15, timeSec: 50, homeCols: [1, 4, 7, 10, 13],
    lanes: [safe(), road(1, 5.0, 1, 3, 0), road(-1, 4.5, 2, 3, 2), road(1, 5.5, 1, 3, 4), safe(), water(-1, 5.0, 2, 2, 0), water(1, 4.5, 2, 2, 2), water(-1, 5.5, 3, 2, 5), water(1, 4.0, 2, 2, 1), home()],
  },
];

// obstacleAt reports whether column-centre cx sits on a lane obstacle at time t
// seconds (periodic train). Must match hopLane.obstacleAt in Go.
export function obstacleAt(l: Lane, t: number, cx: number): boolean {
  if (l.block <= 0) return false;
  const p = l.block + l.gap;
  let u = (cx - l.offset - l.dir * l.speed * t) % p;
  if (u < 0) u += p;
  return u < l.block;
}

// obstacleRects returns [startCol, widthCols] pairs of the obstacle blocks
// visible across a lane of width w at time t, for rendering.
export function obstacleRects(l: Lane, t: number, w: number): [number, number][] {
  if (l.block <= 0) return [];
  const p = l.block + l.gap;
  const shift = l.dir * l.speed * t;
  let start = (l.offset + shift) % p;
  if (start < 0) start += p; // first block start in [0,p)
  const rects: [number, number][] = [];
  for (let x = start - p; x < w + p; x += p) rects.push([x, l.block]);
  return rects;
}
