import { useState } from "react";
import { usePersistedSession } from "../session";
import { useTranslation } from "react-i18next";
import { Link, useSearchParams } from "react-router-dom";
import { createGameRoom } from "../../api";
import { CODE_LEN, NICK_MAX, validNick } from "../validate";
import { useRoom } from "../useRoom";
import { WrongGameNotice } from "../WrongGameNotice";
import { TurnOrder } from "../TurnOrder";
import { RoomBar } from "../RoomBar";
import { LocalSeats, NameAddForm, type LocalPlayer } from "../LocalSeats";

interface ShSeat {
  s: number;
  n: string;
  up: number[];
  hand: number;
  down: number;
  fin?: boolean;
  place?: number;
  gone?: boolean;
}
interface ShView {
  t: "state";
  ph: "lobby" | "play" | "over";
  cur: number;
  dir: number;
  deck: number;
  burned: number;
  pile: number[];
  need: number;
  low: boolean;
  you: number;
  yourHand: number[];
  yourUp: number[];
  yourDown: number;
  source: "hand" | "up" | "down";
  playable: number[];
  winner: number;
  loser: number;
  seats: ShSeat[];
}

const RANK: Record<number, string> = { 11: "J", 12: "Q", 13: "K", 14: "A" };
const label = (r: number) => RANK[r] ?? String(r);
const MAGIC: Record<number, string> = { 2: "reset", 7: "play ≤", 8: "reverse", 10: "burn", 11: "copy" };

export default function ShitheadPage() {
  const { t } = useTranslation();
  const [params] = useSearchParams();
  const [name, setName] = useState(() => localStorage.getItem("totem-game-name") ?? "");
  const [code, setCode] = useState(() => (params.get("code") ?? "").toUpperCase());
  const [session, setSession] = usePersistedSession<{ code: string; players: LocalPlayer[] }>("totem-shithead-session");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  if (session) {
    return (
      <main className="game-page">
        <LocalSeats
          players={session.players}
          onAddPlayer={(p) => setSession((s) => (s ? { ...s, players: [...s.players, p] } : s))}
          addMenu={(submit, cancel) => <NameAddForm submit={submit} cancel={cancel} maxLen={NICK_MAX} />}
          handoff
          renderSeat={(p, seatKey) => (
            <ShitheadRoom code={session.code} name={p.name} seatKey={seatKey} onLeave={() => setSession(null)} />
          )}
        />
      </main>
    );
  }

  const begin = (roomCode: string) => {
    const nick = name.trim();
    localStorage.setItem("totem-game-name", nick);
    setSession({ code: roomCode, players: [{ name: nick }] });
  };
  const guard = () => {
    if (!validNick(name)) {
      setError(t("gameNeedName"));
      return false;
    }
    setError(null);
    return true;
  };
  const create = async () => {
    if (!guard()) return;
    setBusy(true);
    try {
      begin((await createGameRoom("shithead")).code);
    } catch {
      setError(t("gameNoRoom"));
    } finally {
      setBusy(false);
    }
  };
  const join = () => {
    if (!guard()) return;
    const c = code.trim().toUpperCase();
    if (c.length !== CODE_LEN) {
      setError(t("gameBadCode", { n: CODE_LEN }));
      return;
    }
    begin(c);
  };

  return (
    <main className="game-page">
      <div className="panel game-setup">
        <Link className="game-crumb" to="/games">
          {t("gameAllGames")}
        </Link>
        <h2>🃏 {t("gameShithead")}</h2>
        <p className="muted-note">{t("gameShitheadBlurb")}</p>
        <h3>{t("gameYourName")}</h3>
        <input className="trait-search" value={name} maxLength={NICK_MAX} placeholder={t("gameNamePlaceholder")} onChange={(e) => setName(e.target.value)} />
        {error && <p className="game-error">{error}</p>}
        <div className="game-actions">
          <button className="game-btn" disabled={busy} onClick={create}>
            {busy ? t("loading") : t("gameCreate")}
          </button>
          <div className="game-join">
            <input className="trait-search game-codeinput" value={code} maxLength={CODE_LEN} placeholder={t("gameCodePlaceholder")} onChange={(e) => setCode(e.target.value.toUpperCase())} onKeyDown={(e) => e.key === "Enter" && join()} />
            <button className="game-btn ghost" onClick={join}>
              {t("gameJoin")}
            </button>
          </div>
        </div>
      </div>
    </main>
  );
}

function ShitheadRoom({ code, name, onLeave, seatKey = "" }: { code: string; name: string; onLeave: () => void; seatKey?: string }) {
  const { t } = useTranslation();
  const g = useRoom<ShView>(code, name, "", seatKey);
  const [sel, setSel] = useState<number[]>([]); // selected ranks (all the same)
  const v = g.view;
  const bar = <RoomBar code={code} title={t("gameShithead")} infoSlug="shithead" gameSlug="shithead" onLeave={onLeave} />;

  if (g.game && g.game !== "shithead") {
    return <div className="game-room">{bar}<WrongGameNotice actual={g.game} code={code} onLeave={onLeave} /></div>;
  }
  if (g.status === "closed") {
    return <div className="game-room">{bar}<div className="panel game-notice"><h3>{t("gameDisconnected")}</h3><button className="game-btn" onClick={onLeave}>{t("gameBack")}</button></div></div>;
  }
  if (!v) {
    return <div className="game-room">{bar}<p className="muted-note" style={{ padding: "1rem" }}>{g.status === "reconnecting" ? "Reconnecting…" : t("loading")}</p></div>;
  }

  const isHost = g.you >= 0 && g.you === g.host;
  const myTurn = v.cur === v.you;

  if (v.ph === "lobby") {
    return (
      <div className="game-room sh-room">
        {bar}
        <div className="mind-lobby">
          <p className="muted-note">2+ players. Shed all your cards; the last one holding cards is the shithead. Magic: 2 reset · 7 play lower · 8 reverse · 10 burn · J copies · four-of-a-kind burns · four 10s wins.</p>
          <ul className="mind-players">
            {v.seats.map((s) => <li key={s.s} className={s.gone ? "gone" : ""}>🃏 {s.n}{s.s === v.you ? " (you)" : ""}</li>)}
          </ul>
          {isHost ? (
            <button className="game-btn" disabled={v.seats.length < 2} onClick={() => g.send({ t: "start" })}>
              {v.seats.length < 2 ? "Need 2+ players" : "Start game"}
            </button>
          ) : (
            <p className="muted-note">{t("gameHostStarts")}</p>
          )}
        </div>
      </div>
    );
  }

  const top = v.pile.length ? v.pile[v.pile.length - 1] : null;
  const reqText = v.pile.length === 0 ? "anything" : v.low ? `≤ ${label(v.need)}` : `≥ ${label(v.need)}`;

  const clickCard = (r: number) => {
    if (!myTurn || !v.playable.includes(r)) return;
    setSel((cur) => (cur.length && cur[0] !== r ? [r] : [...cur, r]));
  };
  const avail = (r: number) => (v.source === "up" ? v.yourUp : v.yourHand).filter((x) => x === r).length;
  const canAddMore = sel.length > 0 && sel.length < avail(sel[0]);
  const playSel = () => {
    if (sel.length) {
      g.send({ t: "play", cards: sel });
      setSel([]);
    }
  };

  return (
    <div className="game-room sh-room">
      {bar}
      {v.ph === "play" && <TurnOrder players={v.seats} current={v.cur} you={v.you} dir={v.dir} />}

      {/* table of players */}
      <div className="sh-table">
        {v.seats.map((s) => (
          <div key={s.s} className={`sh-seat ${s.s === v.cur ? "turn" : ""} ${s.s === v.you ? "me" : ""}`}>
            <div className="sh-seat-name">
              {s.s === v.cur ? "▶ " : ""}
              {s.n}
              {s.s === v.you ? " (you)" : ""}
              {s.fin ? ` ✓#${s.place}` : ""}
            </div>
            <div className="sh-seat-cards">
              <span className="sh-mini" title="hand">🂠×{s.hand}</span>
              <span className="sh-mini" title="face-down">⬛×{s.down}</span>
              {s.up.map((r, i) => <span key={i} className="sh-card sh-up">{label(r)}</span>)}
            </div>
          </div>
        ))}
      </div>

      {/* pile + status */}
      <div className="sh-center panel">
        <span className="muted-note">Deck {v.deck} · Burned {v.burned} · {v.dir === 1 ? "↻" : "↺"}</span>
        <div className="sh-pile">
          {top == null ? <span className="muted-note">empty pile</span> : <span className={`sh-card sh-top ${MAGIC[top] ? "sh-magic" : ""}`}>{label(top)}</span>}
          {v.pile.length > 1 && <span className="sh-pile-count">×{v.pile.length}</span>}
        </div>
        <span className="muted-note">{v.ph === "play" ? `Play ${reqText}` : ""}</span>
      </div>

      {/* your controls */}
      {v.ph === "play" && (
        <div className="sh-you panel">
          {!myTurn && <p className="muted-note">Waiting for {v.seats.find((s) => s.s === v.cur)?.n}…</p>}
          {myTurn && v.source === "down" && (
            <>
              <p className="muted-note">No cards left but your face-down pile. Flip one — blind:</p>
              <div className="sh-hand">
                {Array.from({ length: v.yourDown }).map((_, i) => (
                  <button key={i} className="sh-card sh-down" onClick={() => g.send({ t: "flip", slot: i })}>?</button>
                ))}
              </div>
            </>
          )}
          {myTurn && v.source !== "down" && (
            <>
              <div className="sh-hand">
                {(v.source === "up" ? v.yourUp : v.yourHand).map((r, i) => {
                  const ok = v.playable.includes(r);
                  const selCount = sel.filter((x) => x === r).length;
                  return (
                    <button
                      key={i}
                      className={`sh-card ${ok ? "playable" : "dim"} ${selCount > 0 ? "sel" : ""} ${MAGIC[r] ? "sh-magic" : ""}`}
                      disabled={!ok}
                      onClick={() => clickCard(r)}
                      title={MAGIC[r] ?? ""}
                    >
                      {label(r)}
                    </button>
                  );
                })}
              </div>
              <div className="sh-actions">
                <button className="game-btn" disabled={!sel.length} onClick={playSel}>
                  Play {sel.length ? sel.map(label).join(" ") : ""}
                </button>
                {canAddMore && <span className="muted-note">tap another {label(sel[0])} to add</span>}
                <button className="game-btn ghost" onClick={() => { setSel([]); g.send({ t: "pickup" }); }}>
                  Pick up pile
                </button>
              </div>
            </>
          )}
        </div>
      )}

      {v.ph === "over" && (
        <div className="sh-you panel mind-over">
          {v.winner >= 0 ? (
            <h3>🏆 {v.seats.find((s) => s.s === v.winner)?.n} wins with four 10s!</h3>
          ) : (
            <h3>💩 {v.seats.find((s) => s.s === v.loser)?.n} is the shithead!</h3>
          )}
          <ol className="sh-standings">
            {[...v.seats].filter((s) => s.fin).sort((a, b) => (a.place ?? 0) - (b.place ?? 0)).map((s) => (
              <li key={s.s}>{s.n}</li>
            ))}
          </ol>
          {isHost && <button className="game-btn" onClick={() => g.send({ t: "restart" })}>{t("gameNextRound")}</button>}
        </div>
      )}
    </div>
  );
}
