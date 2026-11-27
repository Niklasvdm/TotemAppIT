// A compact, shared "turn order" strip: the players drawn in play order with the current
// turn pinned, (you) marked, and the play direction shown. Seats arrive already in rotation
// order (every turn game builds its view list from g.order), so this just draws the sequence
// that the per-game boards previously only hinted at with a single "active" marker. Used by
// every game with a linear seat rotation (not the team games or the simultaneous ones).
//
// Fields differ per game, so the caller maps them: `current` is whose turn it is (the attacker
// in Durak), `dir` flips the arrows when play reverses (Shithead's 2s/8s), and `defender` marks
// the one extra role Durak needs. The names stay in fixed seat order; only the arrows flip, so
// the sequence never jumps around.

export type TurnPlayer = { s: number; n: string; gone?: boolean; out?: boolean };

export function TurnOrder({ players, current, you, dir = 1, defender, curIcon = "▶", label }: {
  players: TurnPlayer[];
  current?: number;
  you: number;
  dir?: number;        // +1 forward, -1 reversed (arrows flip); default +1
  defender?: number;   // Durak: also mark the defender
  curIcon?: string;    // glyph on the current seat (Durak passes the attacker sword)
  label?: string;      // optional leading caption, e.g. localized "Turn order"
}) {
  if (players.length < 2) return null;
  const arrow = dir < 0 ? "←" : "→";
  return (
    <div className="turn-order" aria-label={label ?? "turn order"}>
      {label && <span className="turn-order-label">{label}</span>}
      <span className="turn-order-dir" title={dir < 0 ? "Play is reversed" : "Play direction"}>{dir < 0 ? "↺" : "↻"}</span>
      {players.map((p, i) => {
        const cls = ["turn-order-seat",
          p.s === current ? "cur" : "",
          p.s === defender ? "def" : "",
          p.s === you ? "you" : "",
          (p.gone || p.out) ? "dim" : "",
        ].filter(Boolean).join(" ");
        return (
          <span key={p.s} className="turn-order-step">
            {i > 0 && <span className="turn-order-arrow">{arrow}</span>}
            <span className={cls}>
              {p.s === current && <span className="turn-order-pin">{curIcon}</span>}
              {p.s === defender && p.s !== current && <span className="turn-order-pin">🛡</span>}
              {p.n}{p.s === you ? " (you)" : ""}
            </span>
          </span>
        );
      })}
    </div>
  );
}
