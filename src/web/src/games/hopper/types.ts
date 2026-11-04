// Wire shapes for Hopper, mirroring the hopSnapshot / hopMeDTO / hopRaceDTO
// structs in internal/game/hopper.go. Keep both sides in step.

export interface HopMe {
  lvl: number;
  fx: number;
  row: number;
  alive: boolean;
  lives: number;
  score: number;
  homes: boolean[];
  fin: boolean;
  dead: boolean;
  tl: number; // seconds left this life
}

export interface HopRace {
  s: number;
  n: string;
  lvl: number;
  h: number; // home slots filled on the current level
  score: number;
  fin: boolean;
  dead: boolean;
}

export interface HopSnapshot {
  t: "state";
  k: number; // obstacle-time tick
  hz: number;
  ph: "lobby" | "play" | "over";
  win: number;
  me?: HopMe;
  race: HopRace[];
}

// HopHud is the low-frequency slice the React HUD renders (see net.ts); the
// canvas reads the full snapshot from a ref instead.
export interface HopHud {
  ph: "lobby" | "play" | "over";
  win: number;
  race: HopRace[];
  lvl: number;
  lives: number;
  score: number;
  homes: boolean[];
  tl: number;
  alive: boolean;
  fin: boolean;
  dead: boolean;
}
