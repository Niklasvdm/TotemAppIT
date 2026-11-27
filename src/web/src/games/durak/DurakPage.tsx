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

interface DuCard {
  r: number;
  s: number;
}
interface DuSeat {
  s: number;
  n: string;
  hand: number;
  out?: boolean;
  gone?: boolean;
}
interface DuView {
  t: "state";
  ph: "lobby" | "play" | "over";
  trump: number;
  trumpCard: DuCard | null;
  deck: number;
  you: number;
  attacker: number;
  defender: number;
  atk: DuCard[];
  def: DuCard[];
  yourHand: DuCard[];
  role: "attack" | "defend" | "watch";
  canTake: boolean;
  canXfer: boolean;
  canDone: boolean;
  loser: number;
  seats: DuSeat[];
}

const SUIT = ["♠", "♥", "♦", "♣"];
const RED = (s: number) => s === 1 || s === 2;
const RANK: Record<number, string> = { 11: "J", 12: "Q", 13: "K", 14: "A" };
const rlabel = (r: number) => RANK[r] ?? String(r);
const beats = (d: DuCard, a: DuCard, trump: number) => {
  if (d.s === a.s) return d.r > a.r;
  return d.s === trump && a.s !== trump;
};
const same = (a: DuCard, b: DuCard) => a.r === b.r && a.s === b.s;

function Card({ c, cls = "", onClick, title, disabled }: { c: DuCard; cls?: string; onClick?: () => void; title?: string; disabled?: boolean }) {
  const inner = (
    <>
      {rlabel(c.r)}
      <span className="du-suit">{SUIT[c.s]}</span>
    </>
  );
  const klass = `du-card ${RED(c.s) ? "du-red" : ""} ${cls}`;
  if (onClick) {
    return (
      <button className={klass} onClick={onClick} title={title} disabled={disabled}>
        {inner}
      </button>
    );
  }
  return <span className={klass} title={title}>{inner}</span>;
}

// The two Durak variants share this whole page; only the slug, labels and the
// lobby blurb differ. The transfer rule itself is server-driven (the classic
// slug never sends canXfer), so the controls need no per-variant branching.
interface DurakCfg {
  slug: string;
  titleKey: string;
  blurbKey: string;
  sessionKey: string;
  lobby: string;
}
// Perevodnoy: the transfer variant (slug "durak"). Durak: plain throw-in, no
// transfer (slug "durak-classic"). The slugs predate the rename and stay as-is
// so live rooms keep working; only the labels differ.
const DURAK_PEREVODNOY: DurakCfg = {
  slug: "durak",
  titleKey: "gamePerevodnoy",
  blurbKey: "gamePerevodnoyBlurb",
  sessionKey: "totem-durak-session",
  lobby: "2+ players (a 36-card deck per 6). Attacker leads, others throw in matching ranks, defender beats, transfers, or takes. One suit is trump. Last player holding cards is the durak.",
};
const DURAK_PLAIN: DurakCfg = {
  slug: "durak-classic",
  titleKey: "gameDurak",
  blurbKey: "gameDurakBlurb",
  sessionKey: "totem-durakclassic-session",
  lobby: "2+ players (a 36-card deck per 6). Attacker leads, others throw in matching ranks, defender beats or takes — no transfers in this variant. One suit is trump. Last player holding cards is the durak.",
};

export default function DurakPage() {
  return <DurakGame cfg={DURAK_PEREVODNOY} />;
}
export function DurakClassicPage() {
  return <DurakGame cfg={DURAK_PLAIN} />;
}

function DurakGame({ cfg }: { cfg: DurakCfg }) {
  const { t } = useTranslation();
  const [params] = useSearchParams();
  const [name, setName] = useState(() => localStorage.getItem("totem-game-name") ?? "");
  const [code, setCode] = useState(() => (params.get("code") ?? "").toUpperCase());
  const [session, setSession] = usePersistedSession<{ code: string; players: LocalPlayer[] }>(cfg.sessionKey);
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
            <DurakRoom cfg={cfg} code={session.code} name={p.name} seatKey={seatKey} onLeave={() => setSession(null)} />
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
      begin((await createGameRoom(cfg.slug)).code);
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
        <h2>🂡 {t(cfg.titleKey)}</h2>
        <p className="muted-note">{t(cfg.blurbKey)}</p>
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

function DurakRoom({ cfg, code, name, onLeave, seatKey = "" }: { cfg: DurakCfg; code: string; name: string; onLeave: () => void; seatKey?: string }) {
  const { t } = useTranslation();
  const g = useRoom<DuView>(code, name, "", seatKey);
  const [target, setTarget] = useState<number | null>(null); // defender: attack index being beaten
  const [sel, setSel] = useState<DuCard[]>([]); // attacker: cards to throw in
  const [xfer, setXfer] = useState(false);
  const v = g.view;
  const bar = <RoomBar code={code} title={t(cfg.titleKey)} infoSlug={cfg.slug} gameSlug={cfg.slug} onLeave={onLeave} />;

  if (g.game && g.game !== cfg.slug) {
    return <div className="game-room">{bar}<WrongGameNotice actual={g.game} code={code} onLeave={onLeave} /></div>;
  }
  if (g.status === "closed") {
    return <div className="game-room">{bar}<div className="panel game-notice"><h3>{t("gameDisconnected")}</h3><button className="game-btn" onClick={onLeave}>{t("gameBack")}</button></div></div>;
  }
  if (!v) {
    return <div className="game-room">{bar}<p className="muted-note" style={{ padding: "1rem" }}>{g.status === "reconnecting" ? "Reconnecting…" : t("loading")}</p></div>;
  }

  const isHost = g.you >= 0 && g.you === g.host;
  const seatName = (s: number) => v.seats.find((x) => x.s === s)?.n ?? "?";

  if (v.ph === "lobby") {
    return (
      <div className="game-room du-room">
        {bar}
        <div className="mind-lobby">
          <p className="muted-note">{cfg.lobby}</p>
          <ul className="mind-players">
            {v.seats.map((s) => <li key={s.s} className={s.gone ? "gone" : ""}>🂡 {s.n}{s.s === v.you ? " (you)" : ""}</li>)}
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

  const ranksOnTable = new Set<number>([...v.atk.map((c) => c.r), ...v.def.filter((c) => c.r).map((c) => c.r)]);
  const opening = v.atk.length === 0 && v.you === v.attacker;

  // --- hand card click, by role ---
  const clickHand = (c: DuCard) => {
    if (v.role === "defend") {
      if (xfer && v.canXfer) {
        g.send({ t: "transfer", card: c });
        setXfer(false);
        return;
      }
      if (target != null && beats(c, v.atk[target], v.trump)) {
        g.send({ t: "defend", idx: target, card: c });
        setTarget(null);
      }
      return;
    }
    if (v.role === "attack") {
      const legal = opening ? sel.length === 0 : ranksOnTable.has(c.r) || sel.some((x) => x.r === c.r);
      if (!legal) return;
      setSel((cur) => (cur.some((x) => same(x, c)) ? cur.filter((x) => !same(x, c)) : [...cur, c]));
    }
  };
  const handPlayable = (c: DuCard) => {
    if (v.role === "defend") {
      if (xfer) return v.atk.length > 0 && c.r === v.atk[0].r;
      return target != null && beats(c, v.atk[target], v.trump);
    }
    if (v.role === "attack") return opening ? sel.length === 0 || sel.some((x) => same(x, c)) : ranksOnTable.has(c.r);
    return false;
  };
  const sendAttack = () => {
    if (sel.length) {
      g.send({ t: "attack", cards: sel });
      setSel([]);
    }
  };

  return (
    <div className="game-room du-room">
      {bar}
      {v.ph === "play" && <TurnOrder players={v.seats} current={v.attacker} defender={v.defender} you={v.you} curIcon="⚔" />}

      {/* trump + deck */}
      <div className="du-head panel">
        <span className="muted-note">Deck {v.deck}</span>
        <span className="du-trumpbox">
          Trump <span className={`du-suit ${RED(v.trump) ? "du-red" : ""}`}>{SUIT[v.trump]}</span>
          {v.trumpCard && <Card c={v.trumpCard} cls="du-trumpcard" />}
        </span>
      </div>

      {/* opponents */}
      <div className="du-seats">
        {v.seats.map((s) => (
          <div key={s.s} className={`du-seat ${s.s === v.attacker ? "atk" : ""} ${s.s === v.defender ? "def" : ""} ${s.s === v.you ? "me" : ""} ${s.out ? "out" : ""}`}>
            <span className="du-seat-name">
              {s.s === v.attacker ? "⚔ " : s.s === v.defender ? "🛡 " : ""}
              {s.n}
              {s.s === v.you ? " (you)" : ""}
            </span>
            <span className="du-mini">{s.out ? "out" : `🂠×${s.hand}`}</span>
          </div>
        ))}
      </div>

      {/* table */}
      <div className="du-table panel">
        {v.atk.length === 0 && <span className="muted-note">{v.you === v.attacker ? "Your lead: play a card." : `Waiting for ${seatName(v.attacker)} to lead…`}</span>}
        <div className="du-pairs">
          {v.atk.map((a, i) => {
            const d = v.def[i];
            const beaten = d && d.r !== 0;
            const selectable = v.role === "defend" && !beaten && !xfer;
            return (
              <div key={i} className={`du-pair ${target === i ? "sel" : ""}`}>
                {selectable ? (
                  <Card c={a} cls="du-atkc" onClick={() => setTarget(i)} title="beat this" />
                ) : (
                  <Card c={a} cls="du-atkc" />
                )}
                {beaten && <Card c={d} cls="du-defc" />}
              </div>
            );
          })}
        </div>
      </div>

      {/* your controls */}
      {v.ph === "play" && (
        <div className="du-you panel">
          <div className="du-rolehint muted-note">
            {v.role === "defend" && (xfer ? "Transfer: tap a matching card." : target != null ? `Beat the ${rlabel(v.atk[target].r)}${SUIT[v.atk[target].s]} — tap a card that beats it.` : "You defend: tap an attacking card, then a card to beat it.")}
            {v.role === "attack" && (opening ? "You attack: tap one card to lead." : "Throw in cards of ranks already on the table.")}
            {v.role === "watch" && `Watching ${seatName(v.defender)} defend…`}
          </div>
          <div className="du-hand">
            {v.yourHand.map((c, i) => {
              const ok = handPlayable(c);
              const isSel = sel.some((x) => same(x, c));
              return <Card key={i} c={c} cls={`${ok ? "playable" : "dim"} ${isSel ? "sel" : ""}`} onClick={() => clickHand(c)} disabled={!ok} />;
            })}
          </div>
          <div className="du-actions">
            {v.role === "attack" && (
              <button className="game-btn" disabled={!sel.length} onClick={sendAttack}>
                {opening ? "Lead" : "Throw in"} {sel.length ? sel.map((c) => rlabel(c.r) + SUIT[c.s]).join(" ") : ""}
              </button>
            )}
            {v.role === "attack" && v.canDone && (
              <button className="game-btn ghost" onClick={() => g.send({ t: "done" })}>
                Done (beat it off)
              </button>
            )}
            {v.role === "defend" && v.canXfer && (
              <button className={`game-btn ghost ${xfer ? "active" : ""}`} onClick={() => { setXfer((x) => !x); setTarget(null); }}>
                {xfer ? "Cancel transfer" : "Transfer"}
              </button>
            )}
            {v.role === "defend" && v.canTake && (
              <button className="game-btn ghost" onClick={() => { setTarget(null); setXfer(false); g.send({ t: "take" }); }}>
                Take the pile
              </button>
            )}
          </div>
        </div>
      )}

      {v.ph === "over" && (
        <div className="du-you panel mind-over">
          {v.loser >= 0 ? <h3>💩 {seatName(v.loser)} is the durak!</h3> : <h3>🤝 A draw — nobody is the durak.</h3>}
          {isHost && <button className="game-btn" onClick={() => g.send({ t: "restart" })}>{t("gameNextRound")}</button>}
        </div>
      )}
    </div>
  );
}
