#!/usr/bin/env python3
"""Generate crisp procedural textures for Vane (V1 Refined) in Blender Cycles."""
import math
import os
from PIL import Image, ImageDraw, ImageFilter

OUT_DIR = os.path.join(os.path.dirname(os.path.abspath(__file__)), "textures")
os.makedirs(OUT_DIR, exist_ok=True)


def make_knurl_bump(w=1024, h=512):
    """Crisp 45-degree diamond knurling height map."""
    img = Image.new("L", (w, h), 0)
    px = img.load()
    freq_x = 48
    freq_y = 24
    for y in range(h):
        for x in range(w):
            u = (x / w) * freq_x
            v = (y / h) * freq_y
            # Diamond pyramid profile
            d1 = abs(((u + v) % 1.0) - 0.5) * 2.0
            d2 = abs(((u - v) % 1.0) - 0.5) * 2.0
            val = min(d1, d2)
            # Sharpen pyramid peak slightly
            val = pow(max(0.0, min(1.0, val)), 0.75)
            px[x, y] = int(val * 255)
    img = img.filter(ImageFilter.GaussianBlur(radius=0.6))
    img.save(os.path.join(OUT_DIR, "knurl_bump.png"))


def make_brushed_metal(w=1024, h=1024):
    """Fine horizontal brushed metal roughness/bump map."""
    import random
    random.seed(42)
    img = Image.new("L", (w, h), 128)
    draw = ImageDraw.Draw(img)
    for y in range(h):
        base = 115 + int(random.gauss(0, 14))
        base = max(60, min(200, base))
        draw.line([(0, y), (w, y)], fill=base)
        for _ in range(3):
            x0 = random.randint(0, w - 1)
            ln = random.randint(40, 260)
            v = max(40, min(220, base + random.randint(-28, 28)))
            draw.line([(x0, y), (min(w - 1, x0 + ln), y)], fill=v)
    img = img.filter(ImageFilter.GaussianBlur(radius=0.4))
    img.save(os.path.join(OUT_DIR, "brushed_metal.png"))


def make_arm_stripes(w=2048, h=512, ss=4):
    """4x supersampled antialiased diagonal matte-obsidian and brushed-silver railway barrier arm texture."""
    sw, sh = w * ss, h * ss
    img = Image.new("RGB", (sw, sh), (16, 18, 19))
    draw = ImageDraw.Draw(img)
    silver = (202, 210, 216)
    # Match exact stripe density of v1 scaled cleanly to sw x sh
    scale = sw / 1024.0
    stripe_period = int(round(148 * scale))
    stripe_w = int(round(68 * scale))
    slant = int(round(145 * scale))
    for x in range(-sh - stripe_period, sw + stripe_period * 2, stripe_period):
        poly = [
            (x, sh),
            (x + stripe_w, sh),
            (x + stripe_w + slant, 0),
            (x + slant, 0),
        ]
        draw.polygon(poly, fill=silver)
    img = img.resize((w, h), Image.Resampling.LANCZOS)
    img.save(os.path.join(OUT_DIR, "arm_stripes.png"))


def render_eyes(name, state):
    """Render 1024x512 crisp phosphor-glow oscilloscope eyes matching approved 3-state sheet."""
    w, h = 1024, 512
    base = Image.new("RGB", (w, h), (4, 6, 5))
    glow = Image.new("RGBA", (w, h), (0, 0, 0, 0))
    sharp = Image.new("RGBA", (w, h), (0, 0, 0, 0))

    if state == "pass":
        core_col = (210, 255, 218, 255)
        halo_col = (143, 214, 148, 255)
        bg_tint = (10, 22, 13)
    elif state == "warn":
        core_col = (255, 232, 160, 255)
        halo_col = (227, 179, 65, 255)
        bg_tint = (22, 16, 6)
    else:
        core_col = (255, 190, 185, 255)
        halo_col = (255, 105, 97, 255)
        bg_tint = (26, 8, 8)

    # Subtle radial phosphor screen backlight
    bd = ImageDraw.Draw(base)
    for r in range(440, 20, -12):
        frac = 1.0 - (r / 440.0)
        c = tuple(int(4 + (bg_tint[i] - 4) * (frac ** 1.6)) for i in range(3))
        bd.ellipse([w // 2 - r, h // 2 - int(r * 0.65), w // 2 + r, h // 2 + int(r * 0.65)], fill=c)

    def draw_shapes(draw, col, stroke_add=0):
        if state == "pass":
            # Warm joyful ^ ^ thick rounded arcs (matching V1 Refined!)
            sw = 34 + stroke_add
            for cx in (335, 689):
                cy = 295
                rx, ry = 88, 92
                pts = []
                for deg in range(202, 339, 3):
                    rad = math.radians(deg)
                    pts.append((cx + math.cos(rad) * rx, cy + math.sin(rad) * ry))
                draw.line(pts, fill=col, width=sw, joint="curve")
                # Rounded end caps
                for px, py in (pts[0], pts[-1]):
                    draw.ellipse([px - sw / 2, py - sw / 2, px + sw / 2, py + sw / 2], fill=col)

        elif state == "warn":
            # Deadpan skeptical o_ಠ amber side-eye (matching 3-state sheet!)
            # Left wide eye with pupil offset right
            lx, ly, lr = 340, 256, 72 + stroke_add // 2
            draw.ellipse([lx - lr, ly - lr, lx + lr, ly + lr], fill=col)
            if stroke_add == 0:
                px, py, pr = lx + 22, ly - 4, 28
                draw.ellipse([px - pr, py - pr, px + pr, py + pr], fill=(12, 10, 6, 255))

            # Right half-lidded flat-top eye
            rx, ry, rr = 678, 250, 74 + stroke_add // 2
            draw.pieslice([rx - rr, ry - rr, rx + rr, ry + rr], start=0, end=180, fill=col)
            sw = 24 + stroke_add
            draw.line([(rx - rr - 14, ry - 4), (rx + rr + 14, ry - 4)], fill=col, width=sw)
            if stroke_add == 0:
                px, py, pr = rx + 20, ry + 26, 24
                draw.ellipse([px - pr, py - pr, px + pr, py + pr], fill=(12, 10, 6, 255))

        else:
            # Fierce furrowed crimson chevrons (matching 3-state sheet!)
            sw = 26 + stroke_add
            # Left angled fierce eye
            draw.polygon([(228, 198), (432, 260), (416, 294), (244, 236)], fill=col)
            draw.arc([252, 192, 412, 334], start=10, end=170, fill=col, width=sw)
            # Pupil dot
            draw.ellipse([322 - 18, 264 - 18, 322 + 18, 264 + 18], fill=col)
            # Right angled fierce eye
            draw.polygon([(796, 198), (592, 260), (608, 294), (780, 236)], fill=col)
            draw.arc([612, 192, 772, 334], start=10, end=170, fill=col, width=sw)
            draw.ellipse([702 - 18, 264 - 18, 702 + 18, 264 + 18], fill=col)

    draw_shapes(ImageDraw.Draw(glow), halo_col, stroke_add=18)
    glow_soft = glow.filter(ImageFilter.GaussianBlur(radius=28))
    glow_mid = glow.filter(ImageFilter.GaussianBlur(radius=10))
    draw_shapes(ImageDraw.Draw(sharp), core_col, stroke_add=0)

    out = base.convert("RGBA")
    out = Image.alpha_composite(out, glow_soft)
    out = Image.alpha_composite(out, glow_mid)
    out = Image.alpha_composite(out, sharp).convert("RGB")
    out.save(os.path.join(OUT_DIR, f"eyes_{name}.png"))


if __name__ == "__main__":
    make_knurl_bump()
    make_brushed_metal()
    make_arm_stripes()
    render_eyes("pass", "pass")
    render_eyes("warn", "warn")
    render_eyes("critical", "critical")
    print(f"Generated textures in {OUT_DIR}")
