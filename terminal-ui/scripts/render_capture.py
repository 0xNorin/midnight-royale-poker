"""Render a tmux -e -N capture to PNG for visual inspection (Pillow, DejaVu)."""
from pathlib import Path
import re
import sys

from PIL import Image, ImageDraw, ImageFont


def palette(i):
    if i < 16:
        return "#" + ("000000 cd0000 00cd00 cdcd00 0000ee cd00cd 00cdcd e5e5e5 "
                      "7f7f7f ff0000 00ff00 ffff00 5c5cff ff00ff 00ffff ffffff").split()[i]
    if i < 232:
        return tuple((0, 95, 135, 175, 215, 255)[(i - 16) // d % 6] for d in (36, 6, 1))
    return (8 + 10 * (i - 232),) * 3


fonts = [ImageFont.truetype("DejaVuSansMono" + suffix + ".ttf", 13) for suffix in ("", "-Bold")]
sgr = re.compile(r"\033\[([0-9;]*)m")


def render(path):
    rows = path.read_text().splitlines()
    im = Image.new("RGB", (8 * max(len(sgr.sub("", row)) for row in rows), len(rows) * 16))
    draw = ImageDraw.Draw(im)
    fg, bg, bold, reverse, underline = "white", "black", False, False, False
    for row, line in enumerate(rows):
        x, y = 0, row * 16
        for index, part in enumerate(sgr.split(line)):
            if index % 2:
                codes = iter(int(n or 0) for n in part.split(";"))
                for code in codes:
                    if code == 0:
                        fg, bg, bold, reverse, underline = "white", "black", False, False, False
                    elif code in (1, 22):
                        bold = code == 1
                    elif code in (2, 3, 23, 29, 9):
                        pass
                    elif code in (4, 24):
                        underline = code == 4
                    elif code in (7, 27):
                        reverse = code == 7
                    elif code in (38, 48):
                        color = palette(next(codes)) if next(codes) == 5 else tuple(next(codes) for _ in range(3))
                        if code == 38:
                            fg = color
                        else:
                            bg = color
                    elif code == 39:
                        fg = "white"
                    elif code == 49:
                        bg = "black"
                    elif 30 <= code <= 37 or 90 <= code <= 97:
                        fg = palette(code % 10 + 8 * (code >= 90))
                    elif 40 <= code <= 47 or 100 <= code <= 107:
                        bg = palette(code % 10 + 8 * (code >= 100))
                    else:
                        raise ValueError(f"unsupported attribute {code}")
                continue
            dfg, dbg = (bg, fg) if reverse else (fg, bg)
            for char in part:
                draw.rectangle((x, y, x + 7, y + 15), fill=dbg)
                if char == "▀":
                    draw.rectangle((x, y, x + 7, y + 7), fill=dfg)
                elif char == "▄":
                    draw.rectangle((x, y + 8, x + 7, y + 15), fill=dfg)
                elif not char.isspace():
                    draw.text((x, y), char, font=fonts[bold], fill=dfg)
                if underline:
                    draw.line((x, y + 14, x + 7, y + 14), fill=dfg)
                x += 8
    im.save(path.with_suffix(".png"))


if __name__ == "__main__":
    for name in sys.argv[1:]:
        render(Path(name))
