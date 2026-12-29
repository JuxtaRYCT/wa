#!/usr/bin/env python3
"""Paints the screens that the tests write (WA_SHOTS=folder go test ./internal/ui) as pictures."""
import json, os, sys
from PIL import Image, ImageDraw, ImageFont
CW, CH, SIZE = 17, 37, 28
home = os.path.expanduser("~/Library/Fonts/")
def font(name, size=SIZE): return ImageFont.truetype(home + name, size)
F = {0: font("JetBrainsMonoNerdFontMono-Regular.ttf"), 1: font("JetBrainsMonoNerdFontMono-Bold.ttf"), 2: font("JetBrainsMonoNerdFontMono-Italic.ttf"), 3: font("JetBrainsMonoNerdFontMono-BoldItalic.ttf")}
ICON = font("JetBrainsMonoNerdFont-Regular.ttf", 30)
EMOJI = ImageFont.truetype("/System/Library/Fonts/Apple Color Emoji.ttc", 160)
OTHER = ImageFont.truetype("/System/Library/Fonts/Supplemental/Arial Unicode.ttf", SIZE)
PAGE = (11, 16, 32)
rgb = lambda c, d: d if c < 0 else (c >> 16 & 255, c >> 8 & 255, c & 255)
pics = {}
def paint(path):
    d = json.load(open(path)); W, H = d["W"], d["H"]
    im = Image.new("RGB", (W * CW, H * CH), PAGE); dr = ImageDraw.Draw(im)
    for i, c in enumerate(d["Cells"]):
        x, y = i % W * CW, i // W * CH
        if c["B"] >= 0: dr.rectangle([x, y, x + CW - 1, y + CH - 1], fill=rgb(c["B"], PAGE))
    for i, c in enumerate(d["Cells"]):
        x, y, t = i % W * CW, i // W * CH, c["T"]
        if c.get("P"):
            if c["P"] not in pics: pics[c["P"]] = Image.open(c["P"]).convert("RGBA")
            p = pics[c["P"]]
            part = p.crop((c["X"] * CW, c["Y"] * CH, c["X"] * CW + CW, c["Y"] * CH + CH)); im.paste(part, (x, y), part); continue
        if t in ("", " "): continue
        color, a, o = rgb(c["F"], (221, 228, 245)), c["A"], ord(t[0])
        box = {"▄": (0, .5, 1, 1), "▀": (0, 0, 1, .5), "█": (0, 0, 1, 1), "▐": (.5, 0, 1, 1), "▌": (0, 0, .5, 1), "▎": (0, 0, .25, 1), "▗": (.5, .5, 1, 1), "▖": (0, .5, .5, 1), "▝": (.5, 0, 1, .5), "▘": (0, 0, .5, .5)}.get(t)
        if t in "▁▂▃▄▅▆▇█" and t != "▄": box = (.08, 1 - ("▁▂▃▄▅▆▇█".index(t) + 1) / 8, .92, 1)
        if box: dr.rectangle([x + box[0] * CW, y + box[1] * CH, x + box[2] * CW - 1, y + box[3] * CH - 1], fill=color); continue
        if t in "─│╭╮╰╯━":
            mx, my, w = x + CW // 2, y + CH // 2, 4 if t == "━" else 2
            if t in "─━": dr.rectangle([x, my - w // 2, x + CW - 1, my + w // 2 - 1], fill=color)
            elif t == "│": dr.rectangle([mx - 1, y, mx, y + CH - 1], fill=color)
            else:
                r = 8; sx, sy = (1 if t in "╭╰" else -1), (1 if t in "╭╮" else -1)
                cx, cy = mx + sx * r, my + sy * r
                s = {"╭": (180, 270), "╮": (270, 360), "╰": (90, 180), "╯": (0, 90)}[t]
                dr.arc([cx - r, cy - r, cx + r, cy + r], *s, fill=color, width=2)
                dr.line([cx, my, x + (CW if sx > 0 else 0), my], fill=color, width=2); dr.line([mx, cy, mx, y + (CH if sy > 0 else 0)], fill=color, width=2)
            continue
        if t in "\ue0b6\ue0b4":
            k = 4; m = Image.new("L", (CW * k, CH * k)); md = ImageDraw.Draw(m)
            md.pieslice([0, 0, CW * 2 * k, CH * k], 90, 270, fill=255) if t == "\ue0b6" else md.pieslice([-CW * k, 0, CW * k, CH * k], -90, 90, fill=255)
            m = m.resize((CW, CH), Image.LANCZOS); im.paste(Image.new("RGB", (CW, CH), color), (x, y), m); continue
        if o >= 0x1F000 and o < 0xF0000 or "\ufe0f" in t or o in range(0x2600, 0x27C0) and t not in "✓✔":
            g = Image.new("RGBA", (200, 200)); ImageDraw.Draw(g).text((0, 0), t, font=EMOJI, embedded_color=True)
            b = g.getbbox()
            if b: g = g.crop(b); g.thumbnail((32, 32), Image.LANCZOS); im.paste(g, (x + (CW * 2 - g.width) // 2, y + (CH - g.height) // 2), g)
            continue
        f = ICON if o >= 0xE000 else F[(1 if a & 1 else 0) + (2 if a & 2 else 0)]
        if o > 0x2E80 and o < 0xE000 or 0x0900 <= o < 0x0E00: f = OTHER
        dr.text((x, y + 30), t, font=f, fill=color, anchor="ls")
        if a & 4: dr.rectangle([x, y + 33, x + CW - 1, y + 34], fill=color)
        if a & 8: dr.rectangle([x, y + 20, x + CW - 1, y + 21], fill=color)
    if d["CX"] >= 0: dr.rectangle([d["CX"] * CW, d["CY"] * CH + 3, d["CX"] * CW + 2, d["CY"] * CH + CH - 4], fill=(255, 111, 181))
    im.save(path[:-5] + ".png")
for p in sys.argv[1:]: paint(p); print(p[:-5] + ".png")
