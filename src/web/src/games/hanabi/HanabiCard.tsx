// Card rendering for Hanabi. The card face carries only its colour and number; everything
// a player has learned about a card sits in CardInfo above it, so hint text never covers
// the number and stays legible on every suit colour.

// Five Hanabi suits. Index matches the backend's colour ints. "White" gets a
// bold outline so it reads as a suit (pure white blends into light surfaces), and
// hidden cards use a dark patterned back (below) so a white card is never mistaken
// for a face-down one.
export const COLORS = [
  { label: "White", css: "#f2f3f7", ink: "#222", border: "#6b7280" },
  { label: "Red", css: "#e1495c", ink: "#fff", border: "#a52a37" },
  { label: "Blue", css: "#3f7fd8", ink: "#fff", border: "#285a9e" },
  { label: "Yellow", css: "#e7c14b", ink: "#222", border: "#b4902a" },
  { label: "Green", css: "#4caf72", ink: "#fff", border: "#2f7d4f" },
];

export interface HanCard {
  color: number; // -1 hidden
  value: number; // 0 hidden
  kc: boolean;
  kv: boolean;
  nc: number[];
  nv: number[];
}

export function CardFace({ c }: { c: HanCard }) {
  const known = c.color >= 0;
  const col = known ? COLORS[c.color] : null;
  const cls = `han-card${known ? "" : " han-back"}${known && c.color === 0 ? " han-white" : ""}`;
  return (
    <div
      className={cls}
      style={col ? { background: col.css, color: col.ink, borderColor: col.border } : undefined}
    >
      <span className="han-card-v">{c.value > 0 ? c.value : "?"}</span>
    </div>
  );
}

// CardInfo is the line(s) of knowledge shown above a card: what hints have told THAT card's
// holder, and what it is known not to be, from the holder's point of view. Shown for every
// hand (yours and others'), so you can see what each teammate already knows about their own
// cards and give more useful hints. A "not" only matters while the holder still doesn't know
// that attribute (kc / kv), judged per attribute (a known colour can still have ruled-out
// numbers). Gating on the holder's knowledge, not on whether YOU can see the face, is what
// makes the ruled-out chips appear under other players' cards too (hints are public info).
export function CardInfo({ c }: { c: HanCard }) {
  const notColors = !c.kc ? (c.nc ?? []) : [];
  const notValues = !c.kv ? (c.nv ?? []) : [];
  return (
    <div className="han-card-info">
      {c.kc && <span className="han-known">✓ colour</span>}
      {c.kv && <span className="han-known">✓ number</span>}
      {notColors.length > 0 && (
        <span className="han-not">
          ≠
          {notColors.map((i) => (
            <span key={i} className="han-not-chip" title={COLORS[i].label} style={{ background: COLORS[i].css, color: COLORS[i].ink, borderColor: COLORS[i].border }}>
              {COLORS[i].label[0]}
            </span>
          ))}
        </span>
      )}
      {notValues.length > 0 && <span className="han-not">≠ {notValues.join(" ")}</span>}
    </div>
  );
}
