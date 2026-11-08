import { useEffect, useState } from "react";
import { usePersistedSession } from "../session";
import { useTranslation } from "react-i18next";
import { Link, useSearchParams } from "react-router-dom";
import { createGameRoom, suggestQuestion, voteQuestion } from "../../api";
import { CODE_LEN, NICK_MAX, validNick } from "../validate";
import { useRoom } from "../useRoom";
import { WrongGameNotice } from "../WrongGameNotice";
import { RoomBar } from "../RoomBar";
import { LocalSeats, NameAddForm, type LocalPlayer } from "../LocalSeats";

interface QRoster {
  s: number;
  n: string;
  gone?: boolean;
}
interface QQuestion {
  slug: string;
  category: string;
  depth: string;
  textEn: string;
  textIt: string;
  textNl: string;
}
interface QView {
  t: "state";
  ph: "lobby" | "play";
  filter: string;
  drawn: number;
  pool: number;
  categories: string[];
  counts: Record<string, number>;
  question: QQuestion | null;
  you: number;
  roster: QRoster[];
}

// Human labels for the category slugs (in-game copy is English, like the other
// game rooms; only the games-index card title/blurb are translated).
const CAT_LABEL: Record<string, string> = {
  icebreaker: "Icebreaker",
  "getting-to-know-you": "Getting to know you",
  deep: "Deep",
  relationship: "Relationship",
  "know-yourself": "Know yourself",
  playful: "Playful",
  "science-tech": "Science & tech",
  "society-history": "Society & history",
  culture: "Culture",
  "big-questions": "Big questions",
  intimate: "Intimate",
};

// Category display groups: personal piles, topic piles, and the adult (18+) tier.
const PERSONAL = ["icebreaker", "getting-to-know-you", "deep", "relationship", "know-yourself", "playful"];
const TOPICS = ["science-tech", "society-history", "culture", "big-questions"];
const ADULT = ["intimate"];

function questionText(q: QQuestion, lang: string): string {
  const byLang: Record<string, string> = { en: q.textEn, it: q.textIt, nl: q.textNl };
  return byLang[lang] || q.textEn || q.textIt || q.textNl || "";
}

export default function QuestionsPage() {
  const { t } = useTranslation();
  const [params] = useSearchParams();
  const [name, setName] = useState(() => localStorage.getItem("totem-game-name") ?? "");
  const [code, setCode] = useState(() => (params.get("code") ?? "").toUpperCase());
  const [session, setSession] = usePersistedSession<{ code: string; players: LocalPlayer[] }>("totem-questions-session");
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
            <QuestionsRoom code={session.code} name={p.name} seatKey={seatKey} onLeave={() => setSession(null)} />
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
      begin((await createGameRoom("questions")).code);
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
        <h2>💬 {t("gameQuestions")}</h2>
        <p className="muted-note">{t("gameQuestionsBlurb")}</p>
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

function QuestionsRoom({ code, name, onLeave, seatKey = "" }: { code: string; name: string; onLeave: () => void; seatKey?: string }) {
  const { t, i18n } = useTranslation();
  const g = useRoom<QView>(code, name, "", seatKey);
  const v = g.view;
  // SFW is opt-out: adult content shows by default; this per-browser toggle hides
  // the 18+ pile and keeps it out of this player's random draws.
  const [sfw, setSfw] = useState<boolean>(() => {
    try {
      return localStorage.getItem("totem-questions-sfw") === "1";
    } catch {
      return false;
    }
  });
  useEffect(() => {
    try {
      localStorage.setItem("totem-questions-sfw", sfw ? "1" : "0");
    } catch {
      /* storage blocked */
    }
  }, [sfw]);
  const bar = <RoomBar code={code} title={t("gameQuestions")} infoSlug="questions" gameSlug="questions" onLeave={onLeave} />;

  if (g.game && g.game !== "questions") {
    return (
      <div className="game-room">
        {bar}
        <WrongGameNotice actual={g.game} code={code} onLeave={onLeave} />
      </div>
    );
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

  if (v.ph === "lobby") {
    return (
      <div className="game-room q-room">
        {bar}
        <div className="mind-lobby">
          <p className="muted-note">
            A drawn question is shown to everyone; talk it over, then draw the next. No winner, no timer.
          </p>
          <ul className="mind-players">
            {v.roster.map((r) => (
              <li key={r.s} className={r.gone ? "gone" : ""}>
                👤 {r.n}
                {r.s === v.you ? " (you)" : ""}
              </li>
            ))}
          </ul>
          {isHost ? (
            <button className="game-btn" disabled={v.pool === 0} onClick={() => g.send({ t: "start" })}>
              {v.pool === 0 ? "No questions loaded" : "Start"}
            </button>
          ) : (
            <p className="muted-note">Waiting for the host to start…</p>
          )}
          <SuggestForm />
        </div>
      </div>
    );
  }

  const present = (group: string[]) => group.filter((c) => v.categories.includes(c));
  const pile = (c: string) => (
    <button key={c} className={`q-pile q-pile-${c}`} onClick={() => g.send({ t: "draw", category: c, sfw })}>
      <span className="q-pile-deck" aria-hidden="true" />
      <span className="q-pile-label">{CAT_LABEL[c] ?? c}</span>
      <span className="q-pile-count">{v.counts?.[c] ?? 0}</span>
    </button>
  );
  const hasAdult = present(ADULT).length > 0;

  return (
    <div className="game-room q-room">
      {bar}

      {/* Category piles: click one to draw from that category. */}
      <div className="q-pilegroups">
        {present(PERSONAL).length > 0 && (
          <section className="q-pilegroup">
            <h4 className="q-grouphead">Personal</h4>
            <div className="q-piles">{present(PERSONAL).map(pile)}</div>
          </section>
        )}
        {present(TOPICS).length > 0 && (
          <section className="q-pilegroup">
            <h4 className="q-grouphead">Topics</h4>
            <div className="q-piles">{present(TOPICS).map(pile)}</div>
          </section>
        )}
        {hasAdult && !sfw && (
          <section className="q-pilegroup">
            <h4 className="q-grouphead">18+</h4>
            <div className="q-piles">{present(ADULT).map(pile)}</div>
          </section>
        )}
      </div>

      {hasAdult && (
        <label className="q-sfw">
          <input type="checkbox" checked={sfw} onChange={(e) => setSfw(e.target.checked)} /> SFW only (hide 18+)
        </label>
      )}

      {v.question ? (
        <QuestionCard q={v.question} lang={i18n.language} />
      ) : (
        <p className="muted-note q-hint">Click a pile above to draw a question.</p>
      )}

      <div className="q-actions">
        <button className="game-btn" disabled={v.categories.length === 0} onClick={() => g.send({ t: "draw", category: "", sfw })}>
          🔀 Random question
        </button>
        {isHost && (
          <button className="game-btn ghost" onClick={() => g.send({ t: "reset" })}>
            End
          </button>
        )}
      </div>

      <SuggestForm />
    </div>
  );
}

function QuestionCard({ q, lang }: { q: QQuestion; lang: string }) {
  // Vote state resets whenever the question changes.
  const [vote, setVote] = useState<"like" | "dislike" | null>(null);
  useEffect(() => setVote(null), [q.slug]);

  const cast = (value: "like" | "dislike") => {
    setVote(value); // optimistic; the vote is a signal, not a score
    voteQuestion(q.slug, value).catch(() => setVote(null));
  };

  return (
    <div className="q-card">
      <div className="q-card-tags">
        <span className="q-tag">{CAT_LABEL[q.category] ?? q.category}</span>
        <span className={`q-tag q-depth-${q.depth}`}>{q.depth}</span>
      </div>
      <p className="q-text">{questionText(q, lang)}</p>
      <div className="q-vote">
        <button
          className={`q-vote-btn ${vote === "like" ? "on" : ""}`}
          aria-label="Like this question"
          onClick={() => cast("like")}
        >
          👍
        </button>
        <button
          className={`q-vote-btn ${vote === "dislike" ? "on" : ""}`}
          aria-label="Dislike this question"
          onClick={() => cast("dislike")}
        >
          👎
        </button>
      </div>
    </div>
  );
}

function SuggestForm() {
  const [open, setOpen] = useState(false);
  const [text, setText] = useState("");
  const [cat, setCat] = useState("");
  const [state, setState] = useState<"idle" | "sending" | "done" | "error">("idle");

  if (!open) {
    return (
      <button className="q-suggest-link" onClick={() => setOpen(true)}>
        + Suggest a question
      </button>
    );
  }
  if (state === "done") {
    return <p className="muted-note">Thanks — your question was sent for review.</p>;
  }

  const submit = () => {
    const txt = text.trim();
    if (txt.length < 5) {
      setState("error");
      return;
    }
    setState("sending");
    suggestQuestion(txt, cat, "")
      .then(() => setState("done"))
      .catch(() => setState("error"));
  };

  return (
    <div className="q-suggest panel">
      <textarea
        className="trait-search"
        rows={2}
        maxLength={200}
        placeholder="Your question…"
        value={text}
        onChange={(e) => setText(e.target.value)}
      />
      <div className="q-suggest-row">
        <select className="q-filter" value={cat} onChange={(e) => setCat(e.target.value)}>
          <option value="">No category</option>
          {Object.entries(CAT_LABEL).map(([k, label]) => (
            <option key={k} value={k}>
              {label}
            </option>
          ))}
        </select>
        <button className="game-btn" disabled={state === "sending"} onClick={submit}>
          {state === "sending" ? "Sending…" : "Send"}
        </button>
        <button className="game-btn ghost" onClick={() => setOpen(false)}>
          Cancel
        </button>
      </div>
      {state === "error" && <p className="game-error">Please enter at least 5 characters.</p>}
    </div>
  );
}
