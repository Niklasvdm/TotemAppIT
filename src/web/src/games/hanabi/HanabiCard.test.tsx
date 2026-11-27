import { describe, it, expect } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { CardFace, CardInfo, type HanCard } from "./HanabiCard";

const card = (over: Partial<HanCard>): HanCard => ({ color: -1, value: 0, kc: false, kv: false, nc: [], nv: [], ...over });

describe("Hanabi card info", () => {
  it("keeps hint knowledge off the card face", () => {
    const c = card({ nc: [1, 2], nv: [3] });
    const face = renderToStaticMarkup(<CardFace c={c} />);
    expect(face).not.toContain("≠");
    expect(face).toContain("?");
  });

  it("lists ruled-out colours and numbers above a hidden card", () => {
    const html = renderToStaticMarkup(<CardInfo c={card({ nc: [1, 2], nv: [3, 5] })} />);
    expect(html).toContain('title="Red"');
    expect(html).toContain('title="Blue"');
    expect(html).toContain("≠ 3 5");
  });

  it("still shows ruled-out numbers once the colour is known", () => {
    const html = renderToStaticMarkup(<CardInfo c={card({ color: 2, kc: true, nv: [4] })} />);
    expect(html).toContain("✓ colour");
    expect(html).toContain("≠ 4");
  });

  it("shows the holder's ruled-out info on a card whose face you can see", () => {
    // An opponent's card: you see the face (color/value set), but the holder hasn't been
    // told (kc/kv false). You should still see what THEY have ruled out, to hint well.
    const html = renderToStaticMarkup(<CardInfo c={card({ color: 2, value: 4, nc: [1], nv: [3] })} />);
    expect(html).toContain('title="Red"');
    expect(html).toContain("≠ 3");
  });

  it("shows no 'not' info once the holder knows both colour and number", () => {
    const html = renderToStaticMarkup(<CardInfo c={card({ color: 2, value: 4, kc: true, kv: true, nc: [1], nv: [3] })} />);
    expect(html).not.toContain("≠");
    expect(html).toContain("✓ colour");
    expect(html).toContain("✓ number");
  });

  it("tolerates null 'not' lists from the wire", () => {
    const c = card({ nc: null as unknown as number[], nv: null as unknown as number[] });
    expect(renderToStaticMarkup(<CardInfo c={c} />)).not.toContain("≠");
  });
});
