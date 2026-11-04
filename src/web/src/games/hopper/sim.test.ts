import { describe, it, expect } from "vitest";
import { LEVELS } from "./levels";
import { newSim, hop, step, HOP_START_LIVES, type Sim } from "./sim";

describe("hopper sim", () => {
  it("starts on level 0 with full lives, alive at the bottom row", () => {
    const s = newSim();
    expect(s.level).toBe(0);
    expect(s.lives).toBe(HOP_START_LIVES);
    expect(s.alive).toBe(true);
    expect(s.row).toBe(0);
    expect(s.timeLeft).toBe(LEVELS[0].timeSec);
  });

  it("scores forward progress on a new furthest row", () => {
    const s = newSim();
    hop(s, 0, 1);
    expect(s.row).toBe(1);
    expect(s.score).toBe(10);
    hop(s, 0, -1); // stepping back does not score
    hop(s, 0, 1);
    expect(s.score).toBe(10);
  });

  it("does not die on the safe start row", () => {
    const s = newSim();
    step(s, 0.016);
    expect(s.alive).toBe(true);
    expect(s.lives).toBe(HOP_START_LIVES);
  });

  it("dies when a car is on its road cell", () => {
    const s = newSim(); // level 0 lane 1 is road(dir 1, speed 2, block 1, gap 5, offset 0)
    s.row = 1;
    s.fx = 0; // centre 0.5 -> on the first car block at t=0
    s.t = 0;
    step(s, 0.016);
    expect(s.alive).toBe(false);
    expect(s.lives).toBe(HOP_START_LIVES - 1);
  });

  it("drowns on open water but rides a log", () => {
    const drown = newSim(); // level 0 lane 5 is water(dir 1, speed 2, block 3, gap 3, offset 0)
    drown.row = 5;
    drown.fx = 3; // centre 3.5 -> in the gap at t=0
    drown.t = 0;
    step(drown, 0.016);
    expect(drown.lives).toBe(HOP_START_LIVES - 1);

    const ride = newSim();
    ride.row = 5;
    ride.fx = 0; // centre 0.5 -> on a log at t=0
    ride.t = 0;
    step(ride, 0.1);
    expect(ride.alive).toBe(true);
    expect(ride.fx).toBeGreaterThan(0); // carried by the log
  });

  it("fills a home slot and respawns with progress kept", () => {
    const s = newSim();
    const lv = LEVELS[0];
    s.row = lv.lanes.length - 1; // home row
    s.fx = lv.homeCols[0];
    step(s, 0.016);
    expect(s.homes[0]).toBe(true);
    expect(s.homesDone).toBe(1);
    expect(s.score).toBeGreaterThanOrEqual(50);
    expect(s.alive).toBe(true); // a fresh frog
    expect(s.row).toBe(0);
  });

  it("finishes the run on clearing the last home slot of the last level", () => {
    const s: Sim = newSim();
    const last = LEVELS.length - 1;
    s.level = last;
    const lv = LEVELS[last];
    s.homes = lv.homeCols.map((_, i) => i < lv.homeCols.length - 1);
    s.homesDone = lv.homeCols.length - 1;
    s.row = lv.lanes.length - 1;
    s.fx = lv.homeCols[lv.homeCols.length - 1];
    step(s, 0.016);
    expect(s.finished).toBe(true);
  });

  it("loses a life when the level timer runs out", () => {
    const s = newSim();
    s.timeLeft = 0.05;
    step(s, 0.2);
    expect(s.lives).toBe(HOP_START_LIVES - 1);
    expect(s.alive).toBe(false);
  });
});
