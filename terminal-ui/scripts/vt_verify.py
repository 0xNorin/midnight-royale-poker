#!/usr/bin/env python3
"""Independent secondary VT100/SGR emulator (pyte) + PNG/diff/artifact helper.

Used by terminal_test.py, conpty_test.py, ssh_test.py, repeat_runner.py, and
replay_case.py to verify terminal output independently of both the game renderer
and the custom Go VT screen in wire_test.go.
"""
from __future__ import annotations

import json
import os
import platform
import re
import subprocess
import time
from pathlib import Path
from typing import Any, Iterable, Optional

import pyte
from pyte import graphics as pyte_graphics
from PIL import Image, ImageDraw, ImageFont


class XTermScreen(pyte.Screen):
    """pyte.Screen subclass that keeps AIXTERM bright colors (90-97/100-107)
    distinct from SGR bold weight (1/22), matching xterm, tmux, and ConPTY."""

    def select_graphic_rendition(self, *attrs):
        if not attrs or attrs == (0,):
            self.cursor.attrs = self.default_char
            return
        replace = {}
        stack = list(reversed(attrs))
        while stack:
            attr = stack.pop()
            if attr == 0:
                replace.update(self.default_char._asdict())
            elif attr in pyte_graphics.FG_ANSI:
                replace["fg"] = pyte_graphics.FG_ANSI[attr]
            elif attr in pyte_graphics.BG_ANSI:
                replace["bg"] = pyte_graphics.BG_ANSI[attr]
            elif attr in pyte_graphics.TEXT:
                t = pyte_graphics.TEXT[attr]
                replace[t[1:]] = t.startswith("+")
            elif attr in pyte_graphics.FG_AIXTERM:
                replace["fg"] = "bright" + pyte_graphics.FG_AIXTERM[attr]
            elif attr in pyte_graphics.BG_AIXTERM:
                replace["bg"] = "bright" + pyte_graphics.BG_AIXTERM[attr]
            elif attr in (pyte_graphics.FG_256, pyte_graphics.BG_256):
                key = "fg" if attr == pyte_graphics.FG_256 else "bg"
                try:
                    n = stack.pop()
                    if n == 5:
                        m = stack.pop()
                        replace[key] = pyte_graphics.FG_BG_256[m]
                    elif n == 2:
                        replace[key] = "{0:02x}{1:02x}{2:02x}".format(
                            stack.pop(), stack.pop(), stack.pop()
                        )
                except IndexError:
                    pass
        self.cursor.attrs = self.cursor.attrs._replace(**replace)

MAX_RAW_VT_BYTES = 2 * 1024 * 1024

ANSI_16 = [
    (0x00, 0x00, 0x00), (0xCD, 0x00, 0x00), (0x00, 0xCD, 0x00), (0xCD, 0xCD, 0x00),
    (0x00, 0x00, 0xEE), (0xCD, 0x00, 0xCD), (0x00, 0xCD, 0xCD), (0xE5, 0xE5, 0xE5),
    (0x7F, 0x7F, 0x7F), (0xFF, 0x00, 0x00), (0x00, 0xFF, 0x00), (0xFF, 0xFF, 0x00),
    (0x5C, 0x5C, 0xFF), (0xFF, 0x00, 0xFF), (0x00, 0xFF, 0xFF), (0xFF, 0xFF, 0xFF),
]

PYTE_NAMED = {
    "black": ANSI_16[0], "red": ANSI_16[1], "green": ANSI_16[2], "brown": ANSI_16[3],
    "yellow": ANSI_16[3], "blue": ANSI_16[4], "magenta": ANSI_16[5], "cyan": ANSI_16[6],
    "white": ANSI_16[7], "brightblack": ANSI_16[8], "brightred": ANSI_16[9],
    "brightgreen": ANSI_16[10], "brightyellow": ANSI_16[11], "brightblue": ANSI_16[12],
    "brightmagenta": ANSI_16[13], "brightcyan": ANSI_16[14], "brightwhite": ANSI_16[15],
}

SECRET_PATTERNS = [
    re.compile(r"Bearer\s+[A-Za-z0-9._~+/=-]+", re.I),
    re.compile(r"-----BEGIN [A-Z ]+PRIVATE KEY-----.*?-----END [A-Z ]+PRIVATE KEY-----", re.S),
    re.compile(r"(token|secret|key|password)=[^\s&\"']+", re.I),
]


def redact_secrets(text: str) -> str:
    for pat in SECRET_PATTERNS:
        text = pat.sub("[REDACTED]", text)
    return text


def pyte_color_to_rgb(color: str, default: tuple[int, int, int]) -> tuple[int, int, int]:
    if not color or color == "default":
        return default
    if color in PYTE_NAMED:
        return PYTE_NAMED[color]
    if len(color) == 6:
        try:
            return (int(color[0:2], 16), int(color[2:4], 16), int(color[4:6], 16))
        except ValueError:
            pass
    return default


def _load_fonts() -> tuple[Any, Any]:
    for base in (
        "/usr/share/fonts/truetype/dejavu/DejaVuSansMono",
        "DejaVuSansMono",
    ):
        try:
            return (
                ImageFont.truetype(base + ".ttf", 13),
                ImageFont.truetype(base + "-Bold.ttf", 13),
            )
        except OSError:
            continue
    d = ImageFont.load_default()
    return (d, d)


_FONTS = None


def get_fonts():
    global _FONTS
    if _FONTS is None:
        _FONTS = _load_fonts()
    return _FONTS


def replay_vt_with_pyte(
    raw: bytes,
    width: int = 104,
    height: int = 40,
    resizes: Optional[Iterable[tuple[int, int, int]]] = None,
) -> pyte.Screen:
    """Feed raw VT bytes into pyte, applying optional (byte_offset, w, h) resizes."""
    screen = XTermScreen(width, height)
    stream = pyte.ByteStream(screen)
    events = sorted(resizes or [], key=lambda x: x[0])
    pos = 0
    for offset, w, h in events:
        offset = max(pos, min(offset, len(raw)))
        if offset > pos:
            stream.feed(raw[pos:offset])
            pos = offset
        screen.resize(h, w)
    if pos < len(raw):
        stream.feed(raw[pos:])
    return screen


def screen_matrix(screen: pyte.Screen) -> list[list[tuple[str, tuple[int, int, int], tuple[int, int, int], bool]]]:
    """Extract normalized visible cells from a pyte.Screen."""
    rows = []
    for y in range(screen.lines):
        row = []
        line = screen.buffer[y]
        for x in range(screen.columns):
            ch = line[x]
            glyph = ch.data or " "
            if glyph == "\u00a0":
                glyph = " "
            fg = pyte_color_to_rgb(ch.fg, (255, 255, 255))
            bg = pyte_color_to_rgb(ch.bg, (0, 0, 0))
            if ch.reverse:
                fg, bg = bg, fg
            # Canonicalize lower half block to upper half block with swapped colors
            # for pure pixel equivalence checks.
            if glyph == "▄":
                glyph = "▀"
                fg, bg = bg, fg
            if glyph == " " and not (ch.underscore or ch.strikethrough):
                fg = (0, 0, 0)
            row.append((glyph, fg, bg, bool(ch.bold)))
        rows.append(row)
    return rows


def render_screen_png(screen: pyte.Screen, path: Path) -> Image.Image:
    """Render a pyte.Screen to a PNG image (supports ▀, ▄, RGB/256/16, bold, reverse)."""
    fonts = get_fonts()
    w, h = screen.columns, screen.lines
    im = Image.new("RGB", (max(1, w * 8), max(1, h * 16)), (0, 0, 0))
    draw = ImageDraw.Draw(im)
    for y in range(h):
        line = screen.buffer[y]
        py = y * 16
        for x in range(w):
            ch = line[x]
            px = x * 8
            fg = pyte_color_to_rgb(ch.fg, (255, 255, 255))
            bg = pyte_color_to_rgb(ch.bg, (0, 0, 0))
            if ch.reverse:
                fg, bg = bg, fg
            draw.rectangle((px, py, px + 7, py + 15), fill=bg)
            glyph = ch.data or " "
            if glyph == "▀":
                draw.rectangle((px, py, px + 7, py + 7), fill=fg)
            elif glyph == "▄":
                draw.rectangle((px, py + 8, px + 7, py + 15), fill=fg)
            elif not glyph.isspace():
                draw.text((px, py), glyph, font=fonts[1 if ch.bold else 0], fill=fg)
            if ch.underscore:
                draw.line((px, py + 14, px + 7, py + 14), fill=fg)
    path.parent.mkdir(parents=True, exist_ok=True)
    im.save(path)
    return im


def diff_screens(
    expected: pyte.Screen,
    actual: pyte.Screen,
    out_dir: Path,
) -> Optional[dict[str, Any]]:
    """Compare two pyte screens; if they differ, write expected/actual/diff PNGs."""
    m_exp = screen_matrix(expected)
    m_act = screen_matrix(actual)
    first_diff = None
    diff_coords: list[tuple[int, int]] = []
    max_y = max(len(m_exp), len(m_act))
    for y in range(max_y):
        r_exp = m_exp[y] if y < len(m_exp) else []
        r_act = m_act[y] if y < len(m_act) else []
        for x in range(max(len(r_exp), len(r_act))):
            c_exp = r_exp[x] if x < len(r_exp) else None
            c_act = r_act[x] if x < len(r_act) else None
            if c_exp != c_act:
                diff_coords.append((x, y))
                if first_diff is None:
                    first_diff = {"x": x, "y": y, "expected": repr(c_exp), "actual": repr(c_act)}
    if first_diff is None:
        return None
    out_dir.mkdir(parents=True, exist_ok=True)
    im_exp = render_screen_png(expected, out_dir / "expected.png")
    im_act = render_screen_png(actual, out_dir / "actual.png")
    diff_im = Image.new("RGB", (max(im_exp.width, im_act.width), max(im_exp.height, im_act.height)), (0, 0, 0))
    diff_im.paste(im_act, (0, 0))
    draw = ImageDraw.Draw(diff_im)
    for x, y in diff_coords:
        draw.rectangle((x * 8, y * 16, x * 8 + 7, y * 16 + 15), outline=(255, 40, 40), width=1)
    diff_im.save(out_dir / "diff.png")
    return {"first_diff": first_diff, "diff_cell_count": len(diff_coords)}


def git_commit() -> str:
    try:
        return subprocess.check_output(["git", "rev-parse", "--short", "HEAD"], text=True, stderr=subprocess.DEVNULL).strip()
    except Exception:
        return "unknown"


def go_version() -> str:
    try:
        return subprocess.check_output(["go", "version"], text=True, stderr=subprocess.DEVNULL).strip()
    except Exception:
        return "unknown"


def save_failure_bundle(
    root: Path,
    *,
    test_name: str,
    env_name: str,
    seed: int,
    width: int,
    height: int,
    profile: str,
    ascii_mode: bool,
    input_trace: list[dict[str, Any]],
    resizes: list[dict[str, Any]],
    raw_vt: bytes,
    error: str,
    expected_screen: Optional[pyte.Screen] = None,
    actual_screen: Optional[pyte.Screen] = None,
) -> Path:
    """Save a bounded, replayable, secret-free failure bundle under test-artifacts/."""
    safe = re.sub(r"[^A-Za-z0-9_.-]+", "_", test_name).strip("_")
    case_dir = root / f"{int(time.time())}-{safe}"
    case_dir.mkdir(parents=True, exist_ok=True)

    capped_vt = raw_vt[:MAX_RAW_VT_BYTES]
    (case_dir / "raw.vt").write_bytes(capped_vt)

    meta: dict[str, Any] = {
        "schema_version": 1,
        "commit": git_commit(),
        "os": f"{platform.system()}/{platform.machine()}",
        "terminal": env_name,
        "go_version": go_version(),
        "test_name": test_name,
        "seed": seed,
        "width": width,
        "height": height,
        "profile": profile,
        "ascii": ascii_mode,
        "input_trace": input_trace,
        "resizes": resizes,
        "raw_vt_bytes": len(capped_vt),
        "raw_vt_truncated": len(raw_vt) > MAX_RAW_VT_BYTES,
        "error": redact_secrets(error),
    }

    if actual_screen is not None:
        (case_dir / "actual.txt").write_text("\n".join(actual_screen.display) + "\n", encoding="utf-8")
        render_screen_png(actual_screen, case_dir / "actual.png")
    if expected_screen is not None:
        (case_dir / "expected.txt").write_text("\n".join(expected_screen.display) + "\n", encoding="utf-8")
        render_screen_png(expected_screen, case_dir / "expected.png")
    if expected_screen is not None and actual_screen is not None:
        diff_info = diff_screens(expected_screen, actual_screen, case_dir)
        if diff_info:
            meta.update(diff_info)

    (case_dir / "case.json").write_text(json.dumps(meta, indent=2) + "\n", encoding="utf-8")
    return case_dir
