"""Big block letters for the conversation screen's title, in the same style as init."""

from __future__ import annotations

from rich.text import Text

SKY = (125, 195, 240)
SAGE = (147, 201, 188)
HEIGHT = 6

GLYPHS: dict[str, tuple[str, ...]] = {
    "A": (
        " █████╗ ",
        "██╔══██╗",
        "███████║",
        "██╔══██║",
        "██║  ██║",
        "╚═╝  ╚═╝",
    ),
    "B": (
        "██████╗ ",
        "██╔══██╗",
        "██████╔╝",
        "██╔══██╗",
        "██████╔╝",
        "╚═════╝ ",
    ),
    "C": (
        " ██████╗",
        "██╔════╝",
        "██║     ",
        "██║     ",
        "╚██████╗",
        " ╚═════╝",
    ),
    "D": (
        "██████╗ ",
        "██╔══██╗",
        "██║  ██║",
        "██║  ██║",
        "██████╔╝",
        "╚═════╝ ",
    ),
    "E": (
        "███████╗",
        "██╔════╝",
        "█████╗  ",
        "██╔══╝  ",
        "███████╗",
        "╚══════╝",
    ),
    "F": (
        "███████╗",
        "██╔════╝",
        "█████╗  ",
        "██╔══╝  ",
        "██║     ",
        "╚═╝     ",
    ),
    "G": (
        " ██████╗ ",
        "██╔════╝ ",
        "██║  ███╗",
        "██║   ██║",
        "╚██████╔╝",
        " ╚═════╝ ",
    ),
    "H": (
        "██╗  ██╗",
        "██║  ██║",
        "███████║",
        "██╔══██║",
        "██║  ██║",
        "╚═╝  ╚═╝",
    ),
    "I": (
        "██╗",
        "██║",
        "██║",
        "██║",
        "██║",
        "╚═╝",
    ),
    "J": (
        "     ██╗",
        "     ██║",
        "     ██║",
        "██   ██║",
        "╚█████╔╝",
        " ╚════╝ ",
    ),
    "K": (
        "██╗  ██╗",
        "██║ ██╔╝",
        "█████╔╝ ",
        "██╔═██╗ ",
        "██║  ██╗",
        "╚═╝  ╚═╝",
    ),
    "L": (
        "██╗     ",
        "██║     ",
        "██║     ",
        "██║     ",
        "███████╗",
        "╚══════╝",
    ),
    "M": (
        "███╗   ███╗",
        "████╗ ████║",
        "██╔████╔██║",
        "██║╚██╔╝██║",
        "██║ ╚═╝ ██║",
        "╚═╝     ╚═╝",
    ),
    "N": (
        "███╗   ██╗",
        "████╗  ██║",
        "██╔██╗ ██║",
        "██║╚██╗██║",
        "██║ ╚████║",
        "╚═╝  ╚═══╝",
    ),
    "O": (
        " ██████╗ ",
        "██╔═══██╗",
        "██║   ██║",
        "██║   ██║",
        "╚██████╔╝",
        " ╚═════╝ ",
    ),
    "P": (
        "██████╗ ",
        "██╔══██╗",
        "██████╔╝",
        "██╔═══╝ ",
        "██║     ",
        "╚═╝     ",
    ),
    "Q": (
        " ██████╗ ",
        "██╔═══██╗",
        "██║   ██║",
        "██║▄▄ ██║",
        "╚██████╔╝",
        " ╚══▀▀═╝ ",
    ),
    "R": (
        "██████╗ ",
        "██╔══██╗",
        "██████╔╝",
        "██╔══██╗",
        "██║  ██║",
        "╚═╝  ╚═╝",
    ),
    "S": (
        "███████╗",
        "██╔════╝",
        "███████╗",
        "╚════██║",
        "███████║",
        "╚══════╝",
    ),
    "T": (
        "████████╗",
        "╚══██╔══╝",
        "   ██║   ",
        "   ██║   ",
        "   ██║   ",
        "   ╚═╝   ",
    ),
    "U": (
        "██╗   ██╗",
        "██║   ██║",
        "██║   ██║",
        "██║   ██║",
        "╚██████╔╝",
        " ╚═════╝ ",
    ),
    "V": (
        "██╗   ██╗",
        "██║   ██║",
        "██║   ██║",
        "╚██╗ ██╔╝",
        " ╚████╔╝ ",
        "  ╚═══╝  ",
    ),
    "W": (
        "██╗    ██╗",
        "██║    ██║",
        "██║ █╗ ██║",
        "██║███╗██║",
        "╚███╔███╔╝",
        " ╚══╝╚══╝ ",
    ),
    "X": (
        "██╗  ██╗",
        "╚██╗██╔╝",
        " ╚███╔╝ ",
        " ██╔██╗ ",
        "██╔╝ ██╗",
        "╚═╝  ╚═╝",
    ),
    "Y": (
        "██╗   ██╗",
        "╚██╗ ██╔╝",
        " ╚████╔╝ ",
        "  ╚██╔╝  ",
        "   ██║   ",
        "   ╚═╝   ",
    ),
    "Z": (
        "███████╗",
        "╚══███╔╝",
        "  ███╔╝ ",
        " ███╔╝  ",
        "███████╗",
        "╚══════╝",
    ),
    "0": (
        " ██████╗ ",
        "██╔═████╗",
        "██║██╔██║",
        "████╔╝██║",
        "╚██████╔╝",
        " ╚═════╝ ",
    ),
    "1": (
        " ██╗",
        "███║",
        "╚██║",
        " ██║",
        " ██║",
        " ╚═╝",
    ),
    "2": (
        "██████╗ ",
        "╚════██╗",
        " █████╔╝",
        "██╔═══╝ ",
        "███████╗",
        "╚══════╝",
    ),
    "3": (
        "██████╗ ",
        "╚════██╗",
        " █████╔╝",
        " ╚═══██╗",
        "██████╔╝",
        "╚═════╝ ",
    ),
    "4": (
        "██╗  ██╗",
        "██║  ██║",
        "███████║",
        "╚════██║",
        "     ██║",
        "     ╚═╝",
    ),
    "5": (
        "███████╗",
        "██╔════╝",
        "███████╗",
        "╚════██║",
        "███████║",
        "╚══════╝",
    ),
    "6": (
        " ██████╗ ",
        "██╔════╝ ",
        "███████╗ ",
        "██╔═══██╗",
        "╚██████╔╝",
        " ╚═════╝ ",
    ),
    "7": (
        "███████╗",
        "╚════██║",
        "    ██╔╝",
        "   ██╔╝ ",
        "   ██║  ",
        "   ╚═╝  ",
    ),
    "8": (
        " █████╗ ",
        "██╔══██╗",
        "╚█████╔╝",
        "██╔══██╗",
        "╚█████╔╝",
        " ╚════╝ ",
    ),
    "9": (
        " █████╗ ",
        "██╔══██╗",
        "╚██████║",
        " ╚═══██║",
        " █████╔╝",
        " ╚════╝ ",
    ),
    "-": (
        "      ",
        "      ",
        "█████╗",
        "╚════╝",
        "      ",
        "      ",
    ),
    ".": (
        "   ",
        "   ",
        "   ",
        "   ",
        "██╗",
        "╚═╝",
    ),
    "!": (
        "██╗",
        "██║",
        "██║",
        "╚═╝",
        "██╗",
        "╚═╝",
    ),
    "?": (
        "██████╗ ",
        "╚════██╗",
        "  ▄███╔╝",
        "  ▀▀══╝ ",
        "  ██╗   ",
        "  ╚═╝   ",
    ),
    "&": (
        "   ██╗   ",
        "   ██║   ",
        "████████╗",
        "██╔═██╔═╝",
        "██████║  ",
        "╚═════╝  ",
    ),
    "'": ("",),
    " ": (
        "   ",
        "   ",
        "   ",
        "   ",
        "   ",
        "   ",
    ),
}


def fits(word: str) -> bool:
    """Whether every letter of a word can be drawn big."""
    return bool(word) and all(c in GLYPHS for c in word.upper())


def width(word: str) -> int:
    """How many columns a word takes in big letters."""
    return sum(len(GLYPHS[c][0]) for c in word.upper())


def _blend(t: float) -> str:
    """The brand colour at a point from 0 (sky) to 1 (sage)."""
    r, g, b = (round(a + (z - a) * t) for a, z in zip(SKY, SAGE, strict=True))
    return f"rgb({r},{g},{b})"


def big(words: str) -> list[Text]:
    """Draw words in big letters, fading from sky to sage across them.

    Args:
        words: Letters, digits, spaces and ``-.!?&'`` only; check with :func:`fits` first.

    Returns:
        Six lines of text.
    """
    total = max(width(words) - 1, 1)
    out = []
    for row in range(HEIGHT):
        line = Text()
        column = 0
        for char in words.upper():
            for piece in GLYPHS[char][row]:
                line.append(piece, style=_blend(column / total))
                column += 1
        line.rstrip()
        out.append(line)
    return out


def title_lines(title: str, columns: int, tagline: str) -> list[Text]:
    """The title as large as the screen allows.

    The longest run of first words that fits is drawn in big letters; the words after it are
    spaced out underneath, as ``init`` shows "NEXALWARE" over "A G E N T O S". When even the
    first word is too wide, or has letters the big font lacks, the title is plain bold text.

    Args:
        title: The agent's title.
        columns: The screen's width.
        tagline: One line under the title.

    Returns:
        The lines to print.
    """
    words = title.split()
    count = 0
    while count < len(words):
        candidate = " ".join(words[: count + 1])
        if not all(fits(w) for w in words[: count + 1]) or width(candidate) > columns - 2:
            break
        count += 1
    if count == 0:
        return [Text(title, style=f"bold {_blend(0)}"), Text(tagline, style="dim")]
    drawn = big(" ".join(words[:count]))
    span = width(" ".join(words[:count]))
    out = list(drawn)
    rest = " ".join(words[count:])
    if rest:
        spaced = "  ".join(rest.upper())
        out.append(Text(spaced.center(span).rstrip(), style="bold"))
    out.append(Text(tagline.center(span).rstrip() if len(tagline) < span else tagline, style="dim"))
    return out
