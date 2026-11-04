// Wire shapes for Hopper, mirroring the hopSnapshot / hopRaceDTO structs in
// internal/game/hopper.go. The sim is client-side now (see sim.ts), so the
// server frame carries only the shared scoreboard: a round generation the client
// watches to (re)seed its local sim, the phase, the winner, and the race table.

export interface HopRace {
  s: number;
  n: string;
  lvl: number;
  h: number; // home slots filled on the current level
  score: number;
  lives: number;
  fin: boolean;
  dead: boolean;
}

export interface HopWire {
  t: "state";
  ph: "lobby" | "play" | "over";
  gen: number; // bumped on each start; a change means "reseed your sim"
  win: number; // winning seat once ph === "over"
  race: HopRace[];
}
