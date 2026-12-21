#!/usr/bin/env python3
# Copyright (C) 2023-2026 QuantumNous
#
# This program is free software: you can redistribute it and/or modify
# it under the terms of the GNU Affero General Public License as
# published by the Free Software Foundation, either version 3 of the
# License, or (at your option) any later version.
#
# This program is distributed in the hope that it will be useful,
# but WITHOUT ANY WARRANTY; without even the implied warranty of
# MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
# GNU Affero General Public License for more details.
#
# You should have received a copy of the GNU Affero General Public License
# along with this program. If not, see <https://www.gnu.org/licenses/>.
#
# For commercial licensing, please contact support@quantumnous.com
"""Build the single-file Smiley Sans display subset used by desktop landing pages.

Usage:
  uvx --with 'fonttools[woff]' python3 web/scripts/build-smiley-subset.py [--source <font-or-slice-dir>]

When --source is omitted, existing multi-slice *.woff2 files in
web/src/features/omnimux-landing/desktop/assets/cn/fonts/smiley/ are merged.
After old slices are removed, pass --source pointing to Smiley Sans Oblique
(.ttf/.otf/.woff2) or a directory containing the cn-font-split slices.
"""

from __future__ import annotations

import argparse
import glob
import io
import json
import os
import re
import sys
from pathlib import Path

from fontTools.merge import Merger
from fontTools.subset import Options, Subsetter
from fontTools.ttLib import TTFont

REPO_ROOT = Path(__file__).resolve().parents[2]
SMILEY_DIR = (
    REPO_ROOT
    / "web/src/features/omnimux-landing/desktop/assets/cn/fonts/smiley"
)
DESKTOP_DIR = REPO_ROOT / "web/src/features/omnimux-landing/desktop"
OUTPUT_WOFF2 = SMILEY_DIR / "smiley-display.woff2"
OUTPUT_MANIFEST = SMILEY_DIR / "subset-chars.json"
OUTPUT_CSS = SMILEY_DIR / "result.css"

COMMON_CJK_PUNCT = (
    "、。，．！？：；（）【】《》「」『』“”‘’—…～＋－×÷％￥€£¥©®™°"
)

_STR_KEY_RE = re.compile(
    r"""(?i)\b(?!subtitle\b)(?:[a-z0-9_]*(?:h1|h2|title|bigmark|heading)|titleA|titleB|value)\s*:\s*(?:\n\s*)?(?:'((?:\\.|[^'\\])*)'|"((?:\\.|[^"\\])*)")""",
    re.MULTILINE,
)
_PLATFORMS_RE = re.compile(r"\bplatforms\s*:\s*\[([^\]]+)\]", re.DOTALL)
_QUOTED_STR_RE = re.compile(r"'((?:\\.|[^'\\])*)'" + r'|"((?:\\.|[^"\\])*)"')
_ESCAPE_RE = re.compile(
    r"\\(?:u\{([0-9a-fA-F]+)\}|u([0-9a-fA-F]{4})|x([0-9a-fA-F]{2})|(.))"
)
_SIMPLE_ESCAPES = {
    "n": "\n",
    "r": "\r",
    "t": "\t",
    "b": "\b",
    "f": "\f",
    "v": "\v",
    "0": "\0",
    "'": "'",
    '"': '"',
    "\\": "\\",
}


def unescape_ts_string(raw: str) -> str:
    def replace(match: re.Match[str]) -> str:
        if match.group(1):
            return chr(int(match.group(1), 16))
        if match.group(2):
            return chr(int(match.group(2), 16))
        if match.group(3):
            return chr(int(match.group(3), 16))
        ch = match.group(4)
        return _SIMPLE_ESCAPES.get(ch, ch)

    return _ESCAPE_RE.sub(replace, raw)


def collect_source_files() -> list[Path]:
    patterns = [
        str(DESKTOP_DIR / "i18n/locales/*.ts"),
        str(DESKTOP_DIR / "agent/locales/*.ts"),
        str(DESKTOP_DIR / "tools/locales/*.ts"),
        str(DESKTOP_DIR / "tools/catalog-content.ts"),
    ]
    paths: set[Path] = set()
    for pattern in patterns:
        for hit in glob.glob(pattern):
            paths.add(Path(hit))
    return sorted(paths)


def collect_wanted_codepoints(files: list[Path]) -> set[int]:
    codepoints = set(range(0x20, 0x7F))
    codepoints.update(ord(c) for c in COMMON_CJK_PUNCT)

    for path in files:
        text = path.read_text(encoding="utf-8")
        for match in _STR_KEY_RE.finditer(text):
            raw = match.group(1) if match.group(1) is not None else match.group(2)
            for ch in unescape_ts_string(raw):
                cp = ord(ch)
                if cp >= 0x20:
                    codepoints.add(cp)
        for match in _PLATFORMS_RE.finditer(text):
            for item in _QUOTED_STR_RE.finditer(match.group(1)):
                raw = item.group(1) if item.group(1) is not None else item.group(2)
                for ch in unescape_ts_string(raw):
                    cp = ord(ch)
                    if cp >= 0x20:
                        codepoints.add(cp)

    return codepoints


def format_unicode_range(codepoints: set[int]) -> str:
    if not codepoints:
        return ""
    sorted_cps = sorted(codepoints)
    ranges: list[str] = []
    start = prev = sorted_cps[0]
    for cp in sorted_cps[1:]:
        if cp == prev + 1:
            prev = cp
        else:
            ranges.append(
                f"U+{start:X}" if start == prev else f"U+{start:X}-{prev:X}"
            )
            start = prev = cp
    ranges.append(f"U+{start:X}" if start == prev else f"U+{start:X}-{prev:X}")
    return ",".join(ranges)


def extract_license_header(css_path: Path) -> str:
    if not css_path.exists():
        raise FileNotFoundError(f"Missing CSS file for license header: {css_path}")
    text = css_path.read_text(encoding="utf-8")
    end = text.find("*/")
    if end == -1:
        raise ValueError(f"Missing license comment block in {css_path}")
    return text[: end + 2]


def load_source_font(
    source_arg: str | None, wanted: set[int]
) -> tuple[TTFont, set[int], int]:
    source = Path(source_arg) if source_arg else SMILEY_DIR
    if source.is_file():
        font = TTFont(source)
        cmap = set((font.getBestCmap() or {}).keys())
        return font, cmap & wanted, 1

    if not source.is_dir():
        raise FileNotFoundError(f"Font source does not exist: {source}")

    slice_paths = sorted(
        p
        for p in source.glob("*.woff2")
        if p.name != OUTPUT_WOFF2.name
    )
    if not slice_paths:
        raise RuntimeError(
            "No source font slices found. Pass --source pointing to "
            "Smiley Sans Oblique (.ttf/.otf/.woff2) or a slice directory."
        )

    needed: list[str] = []
    covered: set[int] = set()
    for path in slice_paths:
        with TTFont(path) as slice_font:
            cmap = set((slice_font.getBestCmap() or {}).keys())
        hit = cmap & wanted
        if hit:
            needed.append(str(path))
            covered |= hit

    if not needed:
        raise RuntimeError("None of the source font slices matched wanted codepoints.")

    merged = Merger().merge(needed)
    return merged, covered, len(needed)


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--source",
        help="Path to full Smiley Sans font file or directory of woff2 slices.",
    )
    args = parser.parse_args()

    files = collect_source_files()
    wanted = collect_wanted_codepoints(files)
    font, covered, slice_count = load_source_font(args.source, wanted)

    opts = Options()
    opts.flavor = "woff2"
    opts.layout_features = ["kern", "liga"]
    opts.name_IDs = [0, 1, 2, 3, 4, 5, 6, 13, 14, 16, 17]
    opts.drop_tables += ["vhea", "vmtx", "VORG"]

    subsetter = Subsetter(options=opts)
    subsetter.populate(unicodes=covered)
    subsetter.subset(font)

    buf = io.BytesIO()
    font.flavor = "woff2"
    font.save(buf)
    raw_bytes = buf.getvalue()
    font.close()

    if raw_bytes[:4] != b"wOF2":
        raise RuntimeError(
            f"Expected WOFF2 magic header b'wOF2', got {raw_bytes[:4]!r}"
        )

    with TTFont(io.BytesIO(raw_bytes)) as check_font:
        actual_cmap = set((check_font.getBestCmap() or {}).keys())
        missing = covered - actual_cmap
        if missing:
            raise RuntimeError(
                f"Subset missing {len(missing)} expected codepoints: "
                + ", ".join(f"U+{cp:X}" for cp in sorted(missing)[:20])
            )
        glyph_count = len(check_font.getGlyphOrder())
        tables = sorted(check_font.keys())
        name_ids = sorted({rec.nameID for rec in check_font["name"].names})

    header = extract_license_header(OUTPUT_CSS)
    unicode_range = format_unicode_range(actual_cmap)
    css_out = (
        f"{header}\n\n"
        "@font-face {\n"
        '  font-family: "Smiley Sans Oblique";\n'
        '  src:\n'
        '    local("Smiley Sans Oblique"),\n'
        '    url("./smiley-display.woff2") format("woff2");\n'
        "  font-style: normal;\n"
        "  font-display: swap;\n"
        "  font-weight: 400;\n"
        f"  unicode-range: {unicode_range};\n"
        "}\n"
    )

    sorted_cps = sorted(actual_cmap)
    manifest = {
        "font": OUTPUT_WOFF2.name,
        "count": len(sorted_cps),
        "bytes": len(raw_bytes),
        "codepoints": [f"U+{cp:04X}" for cp in sorted_cps],
        "chars": "".join(chr(cp) for cp in sorted_cps),
    }

    tmp_woff2 = OUTPUT_WOFF2.with_suffix(".woff2.tmp")
    tmp_woff2.write_bytes(raw_bytes)
    os.replace(tmp_woff2, OUTPUT_WOFF2)
    tmp_manifest = OUTPUT_MANIFEST.with_suffix(".json.tmp")
    tmp_manifest.write_text(
        json.dumps(manifest, ensure_ascii=False, indent=2) + "\n",
        encoding="utf-8",
    )
    os.replace(tmp_manifest, OUTPUT_MANIFEST)
    tmp_css = OUTPUT_CSS.with_suffix(".css.tmp")
    tmp_css.write_text(css_out, encoding="utf-8")
    os.replace(tmp_css, OUTPUT_CSS)

    uncovered = sorted(wanted - actual_cmap)
    print(
        f"Built {OUTPUT_WOFF2.name}: {len(raw_bytes)} bytes "
        f"({len(raw_bytes) / 1024:.1f} KB), magic={raw_bytes[:4]!r}, "
        f"slices={slice_count}, glyphs={glyph_count}, covered={len(actual_cmap)}, "
        f"uncovered={len(uncovered)}, nameIDs={name_ids}, tables={','.join(tables)}"
    )
    if uncovered:
        sample = "".join(chr(cp) for cp in uncovered[:40])
        print(f"Uncovered sample (not in source font): {sample!r}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
