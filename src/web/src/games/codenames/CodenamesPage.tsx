import { useEffect, useState } from "react";
import { usePersistedSession } from "../session";
import { useTranslation } from "react-i18next";
import { Link, useSearchParams } from "react-router-dom";
import { createGameRoom } from "../../api";
import { CODE_LEN, NICK_MAX, validNick } from "../validate";
import { useRoom } from "../useRoom";
import { WrongGameNotice } from "../WrongGameNotice";
import { RoomBar } from "../RoomBar";
import { LocalSeats, NameAddForm, type LocalPlayer } from "../LocalSeats";
import { DuoLobby, DuoPlay } from "./Duo";

// Mirrors cnView in internal/game/codenames.go. `key` is present only when the
// server decides this seat is a spymaster — that is the private view. In Duo
// (mode "duo", codenames_duo.go) `key` is this seat's own side of the key card.
export interface CnRoster {
  s: number;
  n: string;
  team: number; // 0 red, 1 blue
  spymaster: boolean;
  gone?: boolean;
}
export interface CnClue {
  word: string;
  count: number;
}
export interface CnView {
  t: "state";
  mode: "teams" | "duo";
  ph: "lobby" | "clue" | "guess" | "sudden" | "over";
  words: string[];
  rev: boolean[];
  shown: string[]; // revealed colours, visible to all ("" while hidden)
  key: string[] | null; // full key, spymasters only
  turn: number;
  clue: CnClue | null;
  guesses: number;
  redLeft: number;
  blueLeft: number;
  winner: number; // -1 none
  you: CnRoster;
  roster: CnRoster[];
  votes: { s: number; tile: number }[]; // team votes this guess (tile, -1 = pass)
  voteReady: boolean; // a value has a majority
  voteTile: number; // majority target: -1 pass, -2 none, else tile
  // Duo only (zeros / empty in teams mode)
  duoBy: boolean[][]; // [side][tile]: shown as a bystander on that side's key
  timers: number; // turns left before sudden death
  found: number; // agents found, out of 15
  duoMine: number; // agents still hidden on your side
  duoGuessed: number; // agents found on the current clue
  duoResult: "" | "win" | "lose";
  partnerKey: string[] | null; // the other side's key, once the game is over
}

const CN_PASS = -1;

const teamName = (t: number) => (t === 1 ? "Blue" : "Red");
// Team colours, matching .cn-red / .cn-blue in styles.css. Used to tint a local
// player's tab so, on a shared device, you see at a glance whose seat each tab is.
const teamColor = (t: number | undefined) => (t === 1 ? "#4b8fe8" : t === 0 ? "#d1495b" : undefined);

export default function CodenamesPage() {
  const { t } = useTranslation();
  const [params] = useSearchParams();

  const [name, setName] = useState(() => localStorage.getItem("totem-game-name") ?? "");
  const [code, setCode] = useState(() => (params.get("code") ?? "").toUpperCase());
  const [session, setSession] = usePersistedSession<{ code: string; players: LocalPlayer[] }>("totem-codenames-session");
  const [teams, setTeams] = useState<Record<string, number>>({}); // seatKey -> team, for tab colours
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
          tabColor={(_p, seatKey) => teamColor(teams[seatKey])}
          renderSeat={(p, seatKey) => (
            <CodenamesRoom
              code={session.code}
              name={p.name}
              seatKey={seatKey}
              onTeam={(team) => setTeams((m) => (m[seatKey] === team ? m : { ...m, [seatKey]: team }))}
              onLeave={() => setSession(null)}
            />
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
      begin((await createGameRoom("codenames")).code);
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
        <h2>🕵️ {t("gameCodenames")}</h2>
        <p className="muted-note">{t("gameCodenamesBlurb")}</p>

        <h3>{t("gameYourName")}</h3>
        <input
          className="trait-search"
          value={name}
          maxLength={NICK_MAX}
          placeholder={t("gameNamePlaceholder")}
          onChange={(e) => setName(e.target.value)}
        />

        {error && <p className="game-error">{error}</p>}

        <div className="game-actions">
          <button className="game-btn" disabled={busy} onClick={create}>
            {busy ? t("loading") : t("gameCreate")}
          </button>
          <div className="game-join">
            <input
              className="trait-search game-codeinput"
              value={code}
              maxLength={CODE_LEN}
              placeholder={t("gameCodePlaceholder")}
              onChange={(e) => setCode(e.target.value.toUpperCase())}
              onKeyDown={(e) => e.key === "Enter" && join()}
            />
            <button className="game-btn ghost" onClick={join}>
              {t("gameJoin")}
            </button>
          </div>
        </div>
      </div>
    </main>
  );
}

function CodenamesRoom({
  code,
  name,
  onLeave,
  seatKey = "",
  onTeam,
}: {
  code: string;
  name: string;
  onLeave: () => void;
  seatKey?: string;
  onTeam?: (team: number) => void;
}) {
  const { t } = useTranslation();
  const g = useRoom<CnView>(code, name, "", seatKey);
  const v = g.view;
  // Report this seat's team up to the page so it can tint the local-player tab.
  const myTeam = v?.you.team;
  useEffect(() => {
    if (myTeam !== undefined) onTeam?.(myTeam);
  }, [myTeam, onTeam]);

  const bar = <RoomBar code={code} title={t("gameCodenames")} infoSlug="codenames" gameSlug="codenames" onLeave={onLeave} />;

  if (g.game && g.game !== "codenames") {

    return <div className="game-room">{bar}<WrongGameNotice actual={g.game} code={code} onLeave={onLeave} /></div>;

  }

  if (g.status === "closed") {
    return (
      <div className="game-room">
        {bar}
        <div className="panel game-notice">
          <h3>{t("gameDisconnected")}</h3>
          <button className="game-btn" onClick={onLeave}>
            {t("gameBack")}
          </button>
        </div>
      </div>
    );
  }
  if (!v) {
    return (
      <div className="game-room">
        {bar}
        <p className="muted-note" style={{ padding: "1rem" }}>
          {g.status === "reconnecting" ? "Reconnecting…" : t("loading")}
        </p>
      </div>
    );
  }

  const isHost = g.you >= 0 && g.you === g.host;
  const myTurn = v.you.team === v.turn;

  return (
    <div className="game-room cn-room">
      {bar}

      {v.ph === "lobby" ? (
        <>
          <ModePicker v={v} isHost={isHost} send={g.send} />
          {v.mode === "duo" ? (
            <DuoLobby v={v} isHost={isHost} send={g.send} />
          ) : (
            <Lobby v={v} isHost={isHost} send={g.send} />
          )}
        </>
      ) : v.mode === "duo" ? (
        <DuoPlay v={v} isHost={isHost} send={g.send} />
      ) : (
        <>
          <Scoreboard v={v} />
          <CnTeamStrip v={v} />
          <Board v={v} onGuess={(i) => g.send({ t: "guess", tile: i })} />
          <Controls v={v} myTurn={myTurn} isHost={isHost} send={g.send} />
        </>
      )}
    </div>
  );
}

// ModePicker switches the lobby between the base team game and Codenames Duo.
// Only the host changes it; Duo is refused by the server with 3+ players seated.
function ModePicker({ v, isHost, send }: { v: CnView; isHost: boolean; send: (m: object) => void }) {
  const tooMany = v.roster.length > 2;
  return (
    <div className="cn-modes">
      <button
        className={`game-btn ${v.mode === "teams" ? "" : "ghost"}`}
        disabled={!isHost}
        onClick={() => send({ t: "mode", mode: "teams" })}
      >
        👥 Teams (4+)
      </button>
      <button
        className={`game-btn ${v.mode === "duo" ? "" : "ghost"}`}
        disabled={!isHost || (tooMany && v.mode !== "duo")}
        title={tooMany ? "Duo is for exactly two players" : undefined}
        onClick={() => send({ t: "mode", mode: "duo" })}
      >
        🤝 Duo (2 players)
      </button>
      {!isHost && <span className="muted-note">The host picks the mode.</span>}
    </div>
  );
}

function Lobby({
  v,
  isHost,
  send,
}: {
  v: CnView;
  isHost: boolean;
  send: (m: object) => void;
}) {
  const setup = (team: number, spymaster: boolean) => send({ t: "setup", team, spymaster });
  const hasSpy = [0, 1].map((tm) => v.roster.some((p) => p.team === tm && p.spymaster));
  const hasGuess = [0, 1].map((tm) => v.roster.some((p) => p.team === tm && !p.spymaster));
  const canStart = hasSpy[0] && hasSpy[1] && hasGuess[0] && hasGuess[1];

  return (
    <div className="cn-lobby">
      <div className="cn-teams">
        {[0, 1].map((tm) => (
          <div key={tm} className={`cn-team cn-team-${tm === 1 ? "blue" : "red"}`}>
            <h3>{teamName(tm)}</h3>
            <ul>
              {v.roster
                .filter((p) => p.team === tm)
                .map((p) => (
                  <li key={p.s} className={p.gone ? "gone" : ""}>
                    {p.spymaster ? "🕵️ " : "👤 "}
                    {p.n}
                    {p.s === v.you.s ? " (you)" : ""}
                  </li>
                ))}
            </ul>
            <div className="cn-join-buttons">
              <button className="game-btn ghost" onClick={() => setup(tm, false)}>
                Join as guesser
              </button>
              <button
                className="game-btn ghost"
                disabled={v.roster.some((p) => p.team === tm && p.spymaster && p.s !== v.you.s)}
                onClick={() => setup(tm, true)}
              >
                {v.roster.some((p) => p.team === tm && p.spymaster && p.s !== v.you.s)
                  ? "Spymaster taken"
                  : "Be spymaster"}
              </button>
            </div>
          </div>
        ))}
      </div>
      {isHost ? (
        <button className="game-btn cn-start" disabled={!canStart} onClick={() => send({ t: "start" })}>
          {canStart ? "Start game" : "Need a spymaster + guesser on each team"}
        </button>
      ) : (
        <p className="muted-note">Waiting for the host to start…</p>
      )}
    </div>
  );
}

// CnTeamStrip shows both teams in-game: your team, teammates, and a 👑 on the
// active team's spymaster (the round's clue-giver / game master).
function CnTeamStrip({ v }: { v: CnView }) {
  return (
    <div className="wl-teams">
      {[0, 1].map((tm) => (
        <div key={tm} className={`wl-teamcard ${tm === v.you.team ? "mine" : ""} ${tm === v.turn ? "active" : ""}`}>
          <h4>
            {teamName(tm)}
            {tm === v.you.team ? " · your team" : ""}
            {tm === v.turn ? " 🎯" : ""}
          </h4>
          <ul>
            {v.roster
              .filter((r) => r.team === tm)
              .map((r) => (
                <li key={r.s} className={r.gone ? "gone" : ""}>
                  {r.spymaster ? (r.team === v.turn ? "👑 " : "🕵️ ") : "👤 "}
                  {r.n}
                  {r.s === v.you.s ? " (you)" : ""}
                </li>
              ))}
          </ul>
        </div>
      ))}
    </div>
  );
}

function Scoreboard({ v }: { v: CnView }) {
  return (
    <div className="cn-score panel">
      <span className="cn-score-red">Red {v.redLeft}</span>
      <span className="cn-turn">
        {v.winner >= 0
          ? `${teamName(v.winner)} wins!`
          : v.ph === "clue"
            ? `${teamName(v.turn)} spymaster is thinking…`
            : v.clue
              ? `${teamName(v.turn)}: “${v.clue.word}” ${v.clue.count}  ·  ${v.guesses} left`
              : `${teamName(v.turn)} guessing`}
      </span>
      <span className="cn-score-blue">Blue {v.blueLeft}</span>
    </div>
  );
}

function Board({ v, onGuess }: { v: CnView; onGuess: (i: number) => void }) {
  const myTurn = v.you.team === v.turn;
  const canGuess = v.ph === "guess" && myTurn && !v.you.spymaster;
  return (
    <div className="cn-board">
      {v.words.map((word, i) => {
        const revealed = v.rev[i];
        const shownCol = revealed ? v.shown[i] : "";
        const spyCol = v.key ? v.key[i] : "";
        const classes = ["cn-tile"];
        if (revealed) classes.push("cn-revealed", `cn-${shownCol}`);
        else if (spyCol) classes.push(`cn-spy-${spyCol}`);
        const clickable = canGuess && !revealed;
        const nVotes = v.votes.filter((x) => x.tile === i).length;
        const iVoted = v.votes.some((x) => x.tile === i && x.s === v.you.s);
        if (iVoted) classes.push("cn-voted");
        return (
          <button
            key={i}
            className={classes.join(" ") + (clickable ? " cn-clickable" : "")}
            disabled={!clickable}
            onClick={() => clickable && onGuess(i)}
          >
            {word}
            {!revealed && nVotes > 0 && <span className="cn-votebadge">{nVotes}</span>}
          </button>
        );
      })}
    </div>
  );
}

function Controls({
  v,
  myTurn,
  isHost,
  send,
}: {
  v: CnView;
  myTurn: boolean;
  isHost: boolean;
  send: (m: object) => void;
}) {
  if (v.ph === "over") {
    return (
      <div className="cn-controls panel">
        <strong>{teamName(v.winner)} wins!</strong>
        {isHost && (
          <button className="game-btn" onClick={() => send({ t: "restart" })}>
            New game
          </button>
        )}
      </div>
    );
  }

  if (v.ph === "clue") {
    if (myTurn && v.you.spymaster) {
      return <ClueForm send={send} />;
    }
    return <p className="muted-note cn-wait">Waiting for the {teamName(v.turn)} spymaster…</p>;
  }

  // guess phase: the team votes a tile (or pass); a majority + Confirm resolves it
  if (myTurn && !v.you.spymaster) {
    const confirmLabel =
      v.voteTile === CN_PASS ? "Confirm: end turn" : v.voteTile >= 0 ? `Confirm: ${v.words[v.voteTile]}` : "Confirm";
    return (
      <div className="cn-controls panel">
        <span className="muted-note">Tap a card to vote (tap again to unvote). A majority, then Confirm.</span>
        <div className="cn-voterow">
          <button className="game-btn ghost" onClick={() => send({ t: "pass" })}>
            Vote to end turn
          </button>
          <button className="game-btn" disabled={!v.voteReady} onClick={() => send({ t: "confirm" })}>
            {confirmLabel}
          </button>
        </div>
      </div>
    );
  }
  return <p className="muted-note cn-wait">{teamName(v.turn)} is guessing…</p>;
}

// ClueForm is the clue-giver's input (spymaster in teams, the clue side in Duo).
export function ClueForm({ send }: { send: (m: object) => void }) {
  const [word, setWord] = useState("");
  const [count, setCount] = useState(1);
  const w = word.trim();
  // Mirror the server's clue rule (codenames.go): a clue is a single word with no
  // whitespace. Show why it can't be submitted rather than silently doing nothing.
  const problem = w === "" ? "" : /\s/.test(w) ? "A clue must be a single word (no spaces)." : "";
  const give = () => {
    if (w === "" || problem) return;
    send({ t: "clue", word: w, count });
    setWord("");
  };
  return (
    <div className="cn-controls panel">
      <input
        className="trait-search"
        value={word}
        placeholder="One-word clue"
        aria-invalid={!!problem}
        onChange={(e) => setWord(e.target.value)}
        onKeyDown={(e) => e.key === "Enter" && give()}
      />
      <select value={count} onChange={(e) => setCount(Number(e.target.value))}>
        {[0, 1, 2, 3, 4, 5, 6, 7, 8, 9].map((n) => (
          <option key={n} value={n}>
            {n === 0 ? "∞" : n}
          </option>
        ))}
      </select>
      <button className="game-btn" onClick={give} disabled={w === "" || !!problem}>
        Give clue
      </button>
      {problem && <p className="game-error cn-clue-error">{problem}</p>}
    </div>
  );
}
