#!/usr/bin/env python3
"""Cut the Hopper art sheets into the game's individual sprites.

Hopper's board is drawn on a canvas (src/web/src/games/hopper/GameRoom.tsx). This
script is the Hopper counterpart of make_enemies.py / make_tiles.py: it takes the
generated sheets (frog, vehicles, terrain, log, home-slot), splits the grids,
strips the flat white background to transparency where a sprite needs it (flooding
in from the corners so an interior white, like an eye highlight, survives), trims
to content, and writes every PNG to src/web/public/sprites/hopper/.

Unlike the crawler, Hopper mixes two kinds of art:
  - SPRITES (frog, vehicles, log, slot): transparent background, trimmed to content.
  - TERRAIN tiles (grass, road, water, hedge): opaque square textures the renderer
    tiles across a lane, so they keep their background and are cropped inward a touch
    to drop the sheet's rounded corners / white gutter.

Usage (paths are the generated sheets, wherever they live):
  scripts/make_hopper.py \\
    --frog frog.png --vehicles vehicles.png --terrain terrain.png \\
    --log log.png --slot slot.png

Re-running refreshes the art with no code change; the renderer blits each PNG and
falls back to its procedural drawing when a file is missing.
"""
import argparse
import os
from collections import Counter

from PIL import Image, ImageDraw

DEFAULT_OUT = "src/web/public/sprites/hopper"


def _learn_bg(rgb: Image.Image) -> list:
    w, h = rgb.size
    px = rgb.load()
    c: Counter = Counter()
    for x in range(0, w, 2):
        for y in (0, 1, h - 2, h - 1):
            c[px[x, y]] += 1
    for y in range(0, h, 2):
        for x in (0, 1, w - 2, w - 1):
            c[px[x, y]] += 1
    shades = []
    for col, _ in c.most_common():
        if all(sum((a - b) ** 2 for a, b in zip(col, s)) > 14 * 14 for s in shades):
            shades.append(col)
        if len(shades) >= 4:
            break
    return shades[:3]


def strip_background(im: Image.Image, thresh: int = 42) -> Image.Image:
    """Flood the flat background to transparency from the four corners, so a white
    highlight inside the sprite survives."""
    im = im.convert("RGBA")
    rgb = im.convert("RGB")
    sentinel = (255, 0, 255)
    w, h = rgb.size
    for seed in [(0, 0), (w - 1, 0), (0, h - 1), (w - 1, h - 1)]:
        ImageDraw.floodfill(rgb, seed, sentinel, thresh=thresh)
    src, dst = rgb.load(), im.load()
    for y in range(h):
        for x in range(w):
            if src[x, y] == sentinel:
                r, g, b, _ = dst[x, y]
                dst[x, y] = (r, g, b, 0)
    return im


def largest_component(im: Image.Image, min_alpha: int = 8) -> Image.Image:
    """Keep only the biggest connected blob of opaque pixels, erasing strays.

    The vehicle sheet's cells do not fill their grid rows, so an even 2x4 cut
    catches a sliver of the truck in the row below inside each car cell. That
    sliver is a separate island, so dropping everything but the largest island
    removes it without touching the vehicle."""
    im = im.convert("RGBA")
    w, h = im.size
    px = im.load()
    label = [-1] * (w * h)
    best_id, best_size, best_pixels = -1, 0, None
    cur = 0
    for sy in range(h):
        for sx in range(w):
            idx = sy * w + sx
            if label[idx] != -1 or px[sx, sy][3] < min_alpha:
                continue
            stack = [idx]
            label[idx] = cur
            pixels = []
            while stack:
                i = stack.pop()
                pixels.append(i)
                cx, cy = i % w, i // w
                for nx, ny in ((cx - 1, cy), (cx + 1, cy), (cx, cy - 1), (cx, cy + 1)):
                    if 0 <= nx < w and 0 <= ny < h:
                        j = ny * w + nx
                        if label[j] == -1 and px[nx, ny][3] >= min_alpha:
                            label[j] = cur
                            stack.append(j)
            if len(pixels) > best_size:
                best_id, best_size, best_pixels = cur, len(pixels), pixels
            cur += 1
    if best_pixels is None:
        return im
    keep = set(best_pixels)
    out = Image.new("RGBA", (w, h), (0, 0, 0, 0))
    op = out.load()
    for i in keep:
        op[i % w, i // w] = px[i % w, i // w]
    return out


def trim(im: Image.Image, pad_frac: float = 0.04) -> Image.Image:
    """Crop to opaque content with a small transparent margin."""
    bbox = im.getbbox()
    if not bbox:
        return im
    im = im.crop(bbox)
    w, h = im.size
    pad = int(max(w, h) * pad_frac)
    canvas = Image.new("RGBA", (w + 2 * pad, h + 2 * pad), (0, 0, 0, 0))
    canvas.paste(im, (pad, pad), im)
    return canvas


def square(im: Image.Image, size: int, pad_frac: float = 0.06) -> Image.Image:
    bbox = im.getbbox()
    if bbox:
        im = im.crop(bbox)
    w, h = im.size
    side = max(w, h)
    pad = int(side * pad_frac)
    canvas = Image.new("RGBA", (side + 2 * pad, side + 2 * pad), (0, 0, 0, 0))
    canvas.paste(im, ((canvas.width - w) // 2, (canvas.height - h) // 2), im)
    return canvas.resize((size, size), Image.LANCZOS)


def cells(img: Image.Image, rows: int, cols: int):
    w, h = img.size
    cw, ch = w / cols, h / rows
    for r in range(rows):
        for c in range(cols):
            yield r, c, img.crop((round(c * cw), round(r * ch), round((c + 1) * cw), round((r + 1) * ch)))


def terrain_tile(cell: Image.Image, size: int = 128, inset: float = 0.10) -> Image.Image:
    """Keep the solid texture; crop inward to drop the sheet's white gutter and the
    tile's rounded corners, leaving a clean square to tile across a lane."""
    rgb = cell.convert("RGB")
    # key the white gutter so getbbox finds the coloured square
    tmp = rgb.convert("RGBA")
    px = tmp.load()
    w, h = tmp.size
    for y in range(h):
        for x in range(w):
            r, g, b, _ = px[x, y]
            if r > 238 and g > 238 and b > 238:
                px[x, y] = (r, g, b, 0)
    bbox = tmp.getbbox()
    if bbox:
        rgb = rgb.crop(bbox)
    w, h = rgb.size
    dx, dy = int(w * inset), int(h * inset)
    rgb = rgb.crop((dx, dy, w - dx, h - dy))
    return rgb.resize((size, size), Image.LANCZOS).convert("RGB")


def main() -> None:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--frog", help="2-frame frog sheet (1 row x 2: idle, hop)")
    ap.add_argument("--vehicles", help="vehicle sheet (2 rows x 4: cars, then trucks)")
    ap.add_argument("--terrain", help="terrain sheet (top row: grass, road, water, hedge)")
    ap.add_argument("--log", help="single log sprite")
    ap.add_argument("--slot", help="single home-slot marker")
    ap.add_argument("--out", default=DEFAULT_OUT)
    ap.add_argument("--size", type=int, default=128)
    args = ap.parse_args()
    os.makedirs(args.out, exist_ok=True)

    def save(im, name):
        im.save(os.path.join(args.out, f"{name}.png"))
        print("wrote", name)

    if args.frog:
        img = Image.open(args.frog).convert("RGBA")
        names = ["frog-idle", "frog-hop"]
        for _, c, cell in cells(img, 1, 2):
            save(square(strip_background(cell), args.size), names[c])

    if args.vehicles:
        img = Image.open(args.vehicles).convert("RGBA")
        for r, c, cell in cells(img, 2, 4):
            kind = "car" if r == 0 else "truck"
            save(trim(largest_component(strip_background(cell))), f"{kind}-{c}")

    if args.terrain:
        img = Image.open(args.terrain).convert("RGBA")
        names = ["grass", "road", "water", "hedge"]
        for r, c, cell in cells(img, 2, 4):
            if r == 0:  # top row only; the sheet pads a surplus second row
                save(terrain_tile(cell, args.size), names[c])

    if args.log:
        # pad 0: the log must reach its block edges so a frog on an end cell has timber under it.
        save(trim(strip_background(Image.open(args.log).convert("RGBA")), pad_frac=0.0), "log")
    if args.slot:
        save(square(strip_background(Image.open(args.slot).convert("RGBA")), args.size), "slot")


if __name__ == "__main__":
    main()
