import { useState } from "react";
import { ClueForm, type CnView } from "./CodenamesPage";

// Codenames Duo client: the two-player co-op mode of the Codenames room. Rules
// live server-side in internal/game/codenames_duo.go; this only renders the view.
// Each seat holds its own side of the key (v.key) and never sees the partner's
// until the game is over (v.partnerKey).

const DUO_AGENTS = 15;
const sideName = (s: number) => (s === 1 ? "Side B" : "Side A");

export function DuoLobby({ v, isHost, send }: { v: CnView; isHost: boolean; send: (m: object) => void }) {
  const onSide = (s: number) => v.roster.filter((p) => p.team === s);
  const canStart = v.roster.length === 2 && onSide(0).length === 1 && onSide(1).length === 1;
  return (
    <div className="cn-lobby">
      <p className="muted-note">
        Co-op for two. You each see your own side of the key and clue each other until all 15 agents are found.
      </p>
      <div className="cn-teams">
        {[0, 1].map((s) => {
          const taken = onSide(s).some((p) => p.s !== v.you.s);
          return (
            <div key={s} className="cn-team cn-team-duo">
              <h3>{sideName(s)}</h3>
              <ul>
                {onSide(s).map((p) => (
                  <li key={p.s} className={p.gone ? "gone" : ""}>
                    🕵️ {p.n}
                    {p.s === v.you.s ? " (you)" : ""}
                  </li>
                ))}
              </ul>
              {v.you.team !== s && (
                <button className="game-btn ghost" disabled={taken} onClick={() => send({ t: "setup", team: s })}>
                  {taken ? "Taken" : "Sit here"}
                </button>
              )}
            </div>
          );
        })}
      </div>
      {isHost ? (
        <button className="game-btn cn-start" disabled={!canStart} onClick={() => send({ t: "start" })}>
          {canStart ? "Start game" : "Need one player on each side"}
        </button>
      ) : (
        <p className="muted-note">Waiting for the host to start…</p>
      )}
    </div>
  );
}

export function DuoPlay({ v, isHost, send }: { v: CnView; isHost: boolean; send: (m: object) => void }) {
  const [showPartner, setShowPartner] = useState(false);
  const me = v.you.team;
  const partner = 1 - me;
  const iClue = v.turn === me;
  const by = v.duoBy ?? [];

  // Which side a tap is judged against, or -1 if this seat cannot tap now.
  const judgedSide = v.ph === "guess" && !iClue ? v.turn : v.ph === "sudden" ? partner : -1;
  const tint = v.ph === "over" && showPartner ? v.partnerKey : v.key;

  return (
    <>
      <DuoScoreboard v={v} iClue={iClue} />
      <div className="cn-board">
        {v.words.map((word, i) => {
          const revealed = v.rev[i];
          const classes = ["cn-tile"];
          if (revealed) classes.push("cn-revealed", v.shown[i] === "assassin" ? "cn-assassin" : "cn-duo-found");
          else if (tint) classes.push(`cn-spy-duo-${tint[i]}`);
          const byMine = !!by[me]?.[i];
          const byPartner = !!by[partner]?.[i];
          const clickable = judgedSide >= 0 && !revealed && !by[judgedSide]?.[i];
          if (!revealed && byMine && byPartner) classes.push("cn-duo-dead");
          return (
            <button
              key={i}
              className={classes.join(" ") + (clickable ? " cn-clickable" : "")}
              disabled={!clickable}
              onClick={() => clickable && send({ t: "guess", tile: i })}
            >
              {word}
              {!revealed && byPartner && (
                <span className="cn-duo-by partner" title={`Bystander on ${sideName(partner)}`}>
                  🚶
                </span>
              )}
              {!revealed && byMine && (
                <span className="cn-duo-by mine" title="Bystander on your side">
                  🚶
                </span>
              )}
            </button>
          );
        })}
      </div>
      <DuoControls
        v={v}
        iClue={iClue}
        isHost={isHost}
        send={send}
        showPartner={showPartner}
        togglePartner={() => setShowPartner((x) => !x)}
      />
    </>
  );
}

function DuoScoreboard({ v, iClue }: { v: CnView; iClue: boolean }) {
  let status: string;
  if (v.ph === "over") status = v.duoResult === "win" ? "Mission complete! 🎉" : "Mission failed";
  else if (v.ph === "sudden") status = "⚠️ Sudden death";
  else if (v.ph === "clue") status = iClue ? "Your clue" : "Partner is thinking of a clue…";
  else status = v.clue ? `“${v.clue.word}” ${v.clue.count === 0 ? "∞" : v.clue.count}` : "Guessing";
  return (
    <div className="cn-score panel">
      <span className="cn-duo-count">
        Agents {v.found}/{DUO_AGENTS}
      </span>
      <span className="cn-turn">{status}</span>
      <span className="cn-duo-count" title="Turns left before sudden death">
        ⏳ {v.timers}
      </span>
    </div>
  );
}

function DuoControls({
  v,
  iClue,
  isHost,
  send,
  showPartner,
  togglePartner,
}: {
  v: CnView;
  iClue: boolean;
  isHost: boolean;
  send: (m: object) => void;
  showPartner: boolean;
  togglePartner: () => void;
}) {
  if (v.ph === "over") {
    return (
      <div className="cn-controls panel">
        <strong>{v.duoResult === "win" ? "You found all 15 agents together." : "The mission is lost."}</strong>
        {v.partnerKey && (
          <button className="game-btn ghost" onClick={togglePartner}>
            {showPartner ? "Show my key" : "Show partner's key"}
          </button>
        )}
        {isHost && (
          <button className="game-btn" onClick={() => send({ t: "restart" })}>
            New game
          </button>
        )}
      </div>
    );
  }

  if (v.ph === "sudden") {
    return (
      <p className="muted-note cn-wait">
        Time is up: no more clues. Either of you may tap a word you think is an agent on your partner's side. Any miss
        loses.
      </p>
    );
  }

  if (v.ph === "clue") {
    if (iClue) {
      return (
        <>
          <ClueForm send={send} />
          <p className="muted-note cn-wait">{v.duoMine} of your agents still hidden.</p>
        </>
      );
    }
    return <p className="muted-note cn-wait">Waiting for your partner's clue…</p>;
  }

  // guess phase
  if (iClue) return <p className="muted-note cn-wait">Your partner is guessing…</p>;
  return (
    <div className="cn-controls panel">
      <span className="muted-note">Tap words. Keep going while you hit agents; a bystander ends the turn.</span>
      <button className="game-btn ghost" disabled={v.duoGuessed === 0} onClick={() => send({ t: "pass" })}>
        {v.duoGuessed === 0 ? "Guess at least one first" : "End turn"}
      </button>
    </div>
  );
}
