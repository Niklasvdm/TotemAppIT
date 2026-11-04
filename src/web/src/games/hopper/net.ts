import { useCallback, useEffect, useRef, useState } from "react";
import type { HopSnapshot, HopHud } from "./types";

// Lean realtime transport for Hopper. Unlike the turn-based useRoom, snapshots
// arrive ~30x/s, so the latest one lives in a ref the canvas reads each frame;
// only a small, low-frequency HUD object (lives/score/level/timer/race) is put
// in React state, and only when it actually changes. Hops are edge-triggered
// (sent on keypress), so there is no per-tick input stream to reconcile.

export type Status = "connecting" | "open" | "reconnecting" | "closed";

export interface Hopper {
  status: Status;
  you: number;
  host: number;
  game: string;
  hz: number;
  snap: React.MutableRefObject<HopSnapshot | null>;
  recvAt: React.MutableRefObject<number>; // performance.now() of the last snapshot
  hud: HopHud | null;
  send: (msg: object) => void;
  leave: () => void;
}

const WINDOW_MS = 5 * 60 * 1000;

export function useHopper(code: string, name: string, seatKey = ""): Hopper {
  const [status, setStatus] = useState<Status>("connecting");
  const [you, setYou] = useState(-1);
  const [host, setHost] = useState(-1);
  const [game, setGame] = useState("");
  const [hz, setHz] = useState(30);
  const [hud, setHud] = useState<HopHud | null>(null);

  const snap = useRef<HopSnapshot | null>(null);
  const recvAt = useRef(0);
  const ws = useRef<WebSocket | null>(null);
  const token = useRef("");
  const lastHud = useRef("");
  const bye = useRef(false);
  const startedAt = useRef(Date.now());
  const retry = useRef(0);

  const connect = useCallback(() => {
    const proto = location.protocol === "https:" ? "wss:" : "ws:";
    const q = new URLSearchParams({ code, name, animal: "" });
    if (token.current) q.set("resume", token.current);
    const sock = new WebSocket(`${proto}//${location.host}/api/v1/games/ws?${q}`);
    ws.current = sock;

    sock.onopen = () => {
      retry.current = 0;
      setStatus("open");
    };
    sock.onmessage = (ev) => {
      let m: Record<string, unknown>;
      try {
        m = JSON.parse(ev.data);
      } catch {
        return;
      }
      switch (m.t) {
        case "welcome":
          setYou(m.you as number);
          setHost(m.host as number);
          setGame((m.game as string) ?? "");
          setHz((m.hz as number) || 30);
          token.current = (m.token as string) ?? token.current;
          break;
        case "roster":
          setHost(m.host as number);
          break;
        case "error":
          break;
        default: {
          // a "state" snapshot
          const s = m as unknown as HopSnapshot;
          snap.current = s;
          recvAt.current = performance.now();
          const h: HopHud = {
            ph: s.ph,
            win: s.win,
            race: s.race ?? [],
            lvl: s.me?.lvl ?? 0,
            lives: s.me?.lives ?? 0,
            score: s.me?.score ?? 0,
            homes: s.me?.homes ?? [],
            tl: Math.ceil(s.me?.tl ?? 0),
            alive: s.me?.alive ?? false,
            fin: s.me?.fin ?? false,
            dead: s.me?.dead ?? false,
          };
          const key = JSON.stringify(h);
          if (key !== lastHud.current) {
            lastHud.current = key;
            setHud(h);
          }
        }
      }
    };
    sock.onclose = () => {
      if (bye.current) {
        setStatus("closed");
        return;
      }
      if (Date.now() - startedAt.current > WINDOW_MS) {
        setStatus("closed");
        return;
      }
      setStatus("reconnecting");
      retry.current += 1;
      const delay = Math.min(300 * 2 ** retry.current, 5000) * (0.5 + Math.random());
      setTimeout(() => {
        if (!bye.current) connect();
      }, delay);
    };
  }, [code, name]);

  useEffect(() => {
    bye.current = false;
    startedAt.current = Date.now();
    connect();
    return () => {
      bye.current = true;
      ws.current?.close();
    };
    // seatKey only distinguishes local pass-the-device seats; code+name drive the socket
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [connect, seatKey]);

  const send = useCallback((msg: object) => {
    const s = ws.current;
    if (s && s.readyState === WebSocket.OPEN) s.send(JSON.stringify(msg));
  }, []);

  const leave = useCallback(() => {
    bye.current = true;
    try {
      ws.current?.send(JSON.stringify({ t: "bye" }));
    } catch {
      /* already closing */
    }
    ws.current?.close();
  }, []);

  return { status, you, host, game, hz, snap, recvAt, hud, send, leave };
}
