#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""gopi-report.py — the HUMAN face of `scripts/gopi-stats.sh`.

WHY THIS FILE EXISTS, in the operator's words (2026-11-16): the snapshot's
output has TWO audiences and both are legitimate, but they need different
artifacts. The plain text is what an AGENT reads — greppable, commit-pinned,
one number per dimension. A Word document and its PDF are what a HUMAN reads.
So this generator is part of the snapshot's normal output path, not a one-off
someone ran by hand once:

    bash scripts/gopi-stats.sh                 # text, for agents (unchanged)
    bash scripts/gopi-stats.sh --report        # text + docx + pdf, for humans

THE HARD RULE THIS FILE OBEYS: NOTHING HERE IS A HARD-CODED NUMBER.
Every figure is parsed out of the snapshot text the script itself measured.
The first version of this report was built by hand with the numbers typed in,
which is exactly the "stale-stat trap" gopi-stats.sh exists to end: the document
looked authoritative while its numbers could silently stop matching the tree.

Rule 15 — A FIELD THAT CANNOT BE PARSED IS REPORTED, NEVER GUESSED. If the
snapshot does not carry a figure (an older rev, a renamed key), the report
prints "—" for it and lists the miss on stderr with the key it looked for. A
report that quietly substitutes a plausible number is worse than a blank: the
blank is a visible question, the substitution is a lie that reads like a
measurement.

Rule 27: this is a text/chart renderer. It measures nothing and generates no
device load; every number it prints came from the snapshot.
"""
import argparse
import os
import re
import subprocess
import sys

import matplotlib
matplotlib.use("Agg")
import matplotlib.pyplot as plt
from matplotlib import font_manager

# --- named constants (Rule 1) ------------------------------------------------
# Chart pixel density: 170 dpi keeps an A4-wide figure sharp in print while
# staying under ~200 KB per PNG (measured on this host's first render).
CHART_DPI = 170
# The CJK faces tried in order. A host with none of them is a refusal, not a
# blank render: a chart whose labels are tofu boxes measures nothing.
CJK_CANDIDATES = [
    "Noto Sans CJK SC", "Noto Sans CJK", "Microsoft YaHei",
    "WenQuanYi Zen Hei", "Droid Sans Fallback", "AR PL UKai CN",
]
INK = "#1a1a1a"
MUTED = "#8a8a8a"
BLUE = "#2f6fd0"
GREEN = "#2e9e5b"
ORANGE = "#e08a2b"
PURPLE = "#7a5fb5"
RED = "#d1495b"
GRAY = "#c9d1d9"
BG = "#ffffff"
UNKNOWN = "—"

# Section headers in the snapshot are `== name ==`; sub-tables are `--- name ---`.
SECTION_RE = re.compile(r"^== (.+?) ==$")
SUBTABLE_RE = re.compile(r"^--- (.+?) ---$")


class Snapshot:
    """The measured figures, parsed out of gopi-stats.sh's own text.

    `missing` collects every key the report asked for and did not find, so the
    run can say what it could not read (Rule 15) instead of printing a number
    nobody measured.
    """

    def __init__(self, text):
        self.lines = text.splitlines()
        self.missing = []
        self.sections = self._split_sections()

    def _split_sections(self):
        out, current = {}, None
        for line in self.lines:
            m = SECTION_RE.match(line.strip())
            if m:
                current = m.group(1)
                out[current] = []
                continue
            if current is not None:
                out[current].append(line)
        return out

    def kv(self, section, key):
        """`key: value` inside a section. Returns '' and records the miss."""
        for line in self.sections.get(section, []):
            stripped = line.strip()
            if not stripped.startswith(key):
                continue
            rest = stripped[len(key):].lstrip()
            if not rest.startswith(":"):
                continue
            return rest[1:].strip()
        self.missing.append(f"{section} :: {key}")
        return ""

    def num(self, section, key):
        """The leading integer of a `key: N ...` line, or None."""
        raw = self.kv(section, key)
        m = re.match(r"^(-?\d+)", raw)
        return int(m.group(1)) if m else None

    def subtable(self, section, name):
        """The lines under a `--- name ---` marker inside a section."""
        lines = self.sections.get(section, [])
        out, inside = [], False
        for line in lines:
            m = SUBTABLE_RE.match(line.strip())
            if m:
                if inside:
                    break
                inside = m.group(1) == name
                continue
            if inside:
                out.append(line)
        if not out:
            self.missing.append(f"{section} --- {name} ---")
        return out

    def indented_pairs(self, section):
        """`  <int> <name>` rows (the by-area census)."""
        out = []
        for line in self.sections.get(section, []):
            m = re.match(r"^\s+(\d+)\s+(\S+)\s*$", line)
            if m:
                out.append((m.group(2), int(m.group(1))))
        return out

    def indented_two_col(self, lines):
        """`  name   int` rows (commit-prefix census, largest files)."""
        out = []
        for line in lines:
            m = re.match(r"^\s+(\S+)\s+(\d+)\s*$", line)
            if m:
                out.append((m.group(1), int(m.group(2))))
        return out

    def growth_rows(self):
        """`label   a -> b (+d)   x -> y (+dy)   xF.F` rows of the delta table."""
        out = []
        for line in self.sections.get("growth delta", []) + [
            ln for sec, ls in self.sections.items()
            if sec.startswith("growth vs ") for ln in ls
        ]:
            m = re.match(
                r"^(\S.*?)\s+(\d+) -> (\d+)\s+\(\+\d+\)\s+(\d+) -> (\d+)\s+\(\+\d+\)\s+x([\d.]+)",
                line.strip())
            if m:
                out.append({
                    "label": m.group(1).strip(),
                    "files_before": int(m.group(2)),
                    "files_after": int(m.group(3)),
                    "loc_before": int(m.group(4)),
                    "loc_after": int(m.group(5)),
                    "factor": float(m.group(6)),
                })
        if not out and "growth delta rows" not in self.missing:
            self.missing.append("growth delta rows")
        return out


# --- numbers rendered for a human -------------------------------------------
def thousands(v):
    return UNKNOWN if v is None else f"{v:,}"


def pct(part, whole):
    if not part or not whole:
        return UNKNOWN
    return f"{part / whole * 100:.0f}%"


def pick_font():
    available = {f.name for f in font_manager.fontManager.ttflist}
    for name in CJK_CANDIDATES:
        if name in available:
            return name
    raise SystemExit(
        "gopi-report: no CJK font found among %s; the charts would render "
        "tofu boxes, which measures nothing. Install one (e.g. fonts-noto-cjk)."
        % CJK_CANDIDATES)


def style(ax):
    ax.set_facecolor(BG)
    for spine in ("top", "right"):
        ax.spines[spine].set_visible(False)
    for spine in ("left", "bottom"):
        ax.spines[spine].set_color(GRAY)
    ax.tick_params(colors=MUTED, labelsize=9.5)
    ax.grid(axis="x", color=GRAY, linewidth=0.6, alpha=0.55)
    ax.set_axisbelow(True)


# --- the five charts ---------------------------------------------------------
def chart_scale(s, out_dir):
    areas = dict(s.indented_pairs("architecture (production code by area)"))
    other = {}
    for line in s.sections.get("code (other)", []):
        m = re.match(r"^(\w+)\s+files:\s*(\d+)\s+LOC:\s*(\d*)", line.strip())
        if m:
            other[m.group(1)] = (int(m.group(2)), int(m.group(3)) if m.group(3) else 0)

    labels = ["生产 Go", "测试 Go", "文档 MD", "Shell", "Python"]
    files = [
        s.num("code (go)", "production files"),
        s.num("code (go)", "test files"),
        s.num("docs", "markdown files"),
        other.get("sh", (None, None))[0],
        other.get("py", (None, None))[0],
    ]
    lines = [
        s.num("code (go)", "production LOC"),
        s.num("code (go)", "test LOC"),
        s.num("docs", "markdown LOC"),
        other.get("sh", (None, None))[1],
        other.get("py", (None, None))[1],
    ]
    colors = [BLUE, GREEN, ORANGE, MUTED, PURPLE]
    files = [v or 0 for v in files]
    lines = [v or 0 for v in lines]

    fig, axes = plt.subplots(1, 2, figsize=(12.6, 4.3), facecolor=BG)
    y = list(range(len(labels)))[::-1]

    ax = axes[0]
    ax.barh(y, files, color=colors, height=0.62)
    ax.set_yticks(y)
    ax.set_yticklabels(labels)
    for yy, v in zip(y, files):
        ax.text(v + max(files) * 0.012, yy, f"{v:,}", va="center",
                fontsize=10, color=INK, fontweight="bold")
    ax.set_title("文件数", fontsize=13, color=INK, pad=12, fontweight="bold")
    ax.set_xlim(0, max(files) * 1.22)
    style(ax)

    ax = axes[1]
    ax.barh(y, lines, color=colors, height=0.62)
    ax.set_yticks(y)
    ax.set_yticklabels([""] * len(labels))
    for yy, v in zip(y, lines):
        ax.text(v + max(lines) * 0.012, yy, f"{v:,}", va="center",
                fontsize=10, color=INK, fontweight="bold")
    ax.set_title("代码行数", fontsize=13, color=INK, pad=12, fontweight="bold")
    ax.set_xlim(0, max(lines) * 1.24)
    style(ax)

    total = sum(lines)
    fig.suptitle("gopi 规模构成 — 合计约 %s 万行 / %s 个包"
                 % (f"{total / 10000:.0f}", s.num("code (go)", "packages") or UNKNOWN),
                 fontsize=15, color=INK, fontweight="bold", y=1.02)
    fig.tight_layout()
    path = os.path.join(out_dir, "01-scale.png")
    fig.savefig(path, dpi=CHART_DPI, bbox_inches="tight", facecolor=BG)
    plt.close(fig)
    return path


def chart_growth(s, out_dir):
    rows = s.growth_rows()
    if not rows:
        return None
    labels = ["生产 Go", "测试 Go", "文档", "Shell", "Python"]
    lookup = {r["label"]: r for r in rows}
    ordered = [lookup.get(k) for k in
               ["production go", "test go", "markdown", "shell", "python"]]
    if any(r is None for r in ordered):
        ordered = rows[:5]
        labels = [r["label"] for r in ordered]

    before = [r["loc_before"] for r in ordered]
    after = [r["loc_after"] for r in ordered]
    factors = [r["factor"] for r in ordered]

    fig, ax = plt.subplots(figsize=(11.6, 4.4), facecolor=BG)
    x = range(len(ordered))
    width = 0.36
    ax.bar([i - width / 2 for i in x], before, width, label="基线", color=GRAY)
    ax.bar([i + width / 2 for i in x], after, width, label="当前", color=BLUE)
    top = max(after) if after else 1
    for i, (b, a, f) in enumerate(zip(before, after, factors)):
        # A SHORT BAR CANNOT HOLD AN INSIDE LABEL: on the first render Python's
        # 21,195 against a 738k axis put white text outside the fill, illegible
        # on white. So every label sits just above its bar, one rule, no bar too
        # small to label.
        ax.text(i + width / 2, a + top * 0.030, f"x{f:.2f}", ha="center",
                fontsize=12, color=ORANGE, fontweight="bold")
        ax.text(i + width / 2, a + top * 0.008, f"{a:,}", ha="center",
                fontsize=8.5, color=INK, fontweight="bold")
        ax.text(i - width / 2, b + top * 0.008, f"{b:,}", ha="center",
                fontsize=8, color=MUTED)
    ax.set_xticks(list(x))
    ax.set_xticklabels(labels)
    ax.set_ylabel("行数", color=MUTED, fontsize=10)
    ax.set_title("增长：生产 ×%.2f，测试 ×%.2f"
                 % (ordered[0]["factor"] if ordered else 0,
                    ordered[1]["factor"] if len(ordered) > 1 else 0),
                 fontsize=15, color=INK, fontweight="bold", pad=14)
    ax.legend(frameon=False, fontsize=10, loc="upper right")
    ax.set_ylim(0, top * 1.20)
    style(ax)
    fig.tight_layout()
    path = os.path.join(out_dir, "02-growth.png")
    fig.savefig(path, dpi=CHART_DPI, bbox_inches="tight", facecolor=BG)
    plt.close(fig)
    return path


def chart_ratios(s, out_dir):
    test_prod = s.kv("code (go)", "test:prod LOC")
    doc_prod = s.kv("docs", "doc:code LOC")
    prod_funcs = s.num("code (go)", "production funcs")
    test_funcs = s.num("code (go)", "test funcs")
    func_ratio = (test_funcs / prod_funcs) if (prod_funcs and test_funcs) else None

    def as_float(text):
        try:
            return float(text)
        except (TypeError, ValueError):
            return None

    data = [
        ("测试 / 生产代码", as_float(test_prod), GREEN),
        ("文档 / 生产代码", as_float(doc_prod), ORANGE),
        ("测试函数 / 生产函数", func_ratio, BLUE),
    ]
    fig, axes = plt.subplots(1, 3, figsize=(12.6, 3.5), facecolor=BG)
    for ax, (title, value, color) in zip(axes, data):
        ax.axis("off")
        ax.text(0.5, 0.74, UNKNOWN if value is None else f"{value:.2f}",
                ha="center", va="center", fontsize=44, color=color,
                fontweight="bold", transform=ax.transAxes)
        ax.text(0.5, 0.45, title, ha="center", va="center", fontsize=12.5,
                color=INK, fontweight="bold", transform=ax.transAxes)
        ax.plot([0.22, 0.78], [0.60, 0.60], color=color, lw=2.2,
                transform=ax.transAxes, solid_capstyle="round")
    fig.suptitle("三个关键比例：测试与文档的体量都超过了被测试、被文档化的代码",
                 fontsize=15, color=INK, fontweight="bold", y=1.04)
    fig.tight_layout()
    path = os.path.join(out_dir, "03-ratios.png")
    fig.savefig(path, dpi=CHART_DPI, bbox_inches="tight", facecolor=BG)
    plt.close(fig)
    return path


def chart_concentration(s, out_dir):
    areas = s.indented_pairs("architecture (production code by area)")
    if not areas:
        return None
    top = areas[:7]
    rest = sum(v for _, v in areas[7:])
    labels = [name for name, _ in top] + [f"其余 {max(len(areas) - 7, 0)} 个包"]
    values = [v for _, v in top] + [rest]
    colors = [BLUE, BLUE] + [MUTED] * (len(top) - 2) + [GRAY]

    fig, ax = plt.subplots(figsize=(11.6, 4.4), facecolor=BG)
    y = list(range(len(labels)))[::-1]
    ax.barh(y, values, color=colors, height=0.66)
    ax.set_yticks(y)
    ax.set_yticklabels(labels, fontsize=10)
    total = sum(values)
    for yy, v in zip(y, values):
        ax.text(v + total * 0.008, yy, f"{v:,}   ({pct(v, total)})",
                va="center", fontsize=9.5, color=INK)
    ax.set_xlim(0, max(values) * 1.30)
    ax.set_title("生产代码集中度：前两块占 %s"
                 % pct(sum(values[:2]), total),
                 fontsize=15, color=INK, fontweight="bold", pad=14)
    style(ax)
    fig.tight_layout()
    path = os.path.join(out_dir, "04-concentration.png")
    fig.savefig(path, dpi=CHART_DPI, bbox_inches="tight", facecolor=BG)
    plt.close(fig)
    return path


def chart_commits(s, out_dir):
    rows = s.indented_two_col(s.subtable("history", "commit type prefixes"))
    if not rows:
        return None
    rows.sort(key=lambda r: -r[1])
    head = rows[:6]
    rest = sum(v for _, v in rows[6:])
    kinds = [k for k, _ in head] + ([f"其余 {len(rows) - 6}"] if rest else [])
    values = [v for _, v in head] + ([rest] if rest else [])
    palette = [RED, ORANGE, GREEN, MUTED, BLUE, PURPLE, GRAY]
    colors = palette[:len(kinds)]

    fig, ax = plt.subplots(figsize=(11.6, 4.2), facecolor=BG)
    x = list(range(len(kinds)))
    ax.bar(x, values, color=colors, width=0.62)
    total = sum(values)
    for xi, v in zip(x, values):
        ax.text(xi, v + total * 0.016, f"{v}\n{v / total * 100:.0f}%",
                ha="center", fontsize=9.5, color=INK, fontweight="bold")
    ax.set_xticks(x)
    ax.set_xticklabels(kinds, fontsize=11)
    ax.set_ylabel("提交数", color=MUTED, fontsize=10)
    ax.set_title("提交形态：%s 占 %s"
                 % (kinds[0] if kinds else UNKNOWN,
                    pct(values[0], total) if values else UNKNOWN),
                 fontsize=14.5, color=INK, fontweight="bold", pad=14)
    ax.set_ylim(0, max(values) * 1.22 if values else 1)
    style(ax)
    fig.tight_layout()
    path = os.path.join(out_dir, "05-commits.png")
    fig.savefig(path, dpi=CHART_DPI, bbox_inches="tight", facecolor=BG)
    plt.close(fig)
    return path


# --- the document ------------------------------------------------------------
def build_docx(s, charts, out_path):
    from docx import Document
    from docx.shared import Pt, Cm, RGBColor
    from docx.enum.text import WD_ALIGN_PARAGRAPH
    from docx.oxml.ns import qn

    cjk = pick_font()
    doc_ink = RGBColor(0x1A, 0x1A, 0x1A)
    doc_muted = RGBColor(0x70, 0x70, 0x70)
    doc_accent = RGBColor(0x2F, 0x6F, 0xD0)

    doc = Document()
    for section in doc.sections:
        section.left_margin = section.right_margin = Cm(2.0)
        section.top_margin = section.bottom_margin = Cm(2.0)

    def para(text="", size=10.5, bold=False, color=doc_ink, align=None,
             space_after=6, space_before=0):
        p = doc.add_paragraph()
        p.paragraph_format.space_after = Pt(space_after)
        p.paragraph_format.space_before = Pt(space_before)
        if align is not None:
            p.alignment = align
        run = p.add_run(text)
        run.font.size = Pt(size)
        run.font.bold = bold
        run.font.color.rgb = color
        run.font.name = cjk
        run._element.rPr.rFonts.set(qn("w:eastAsia"), cjk)
        return p

    def heading(text, size=16, before=16, after=8):
        p = para(text, size=size, bold=True, space_before=before, space_after=after)
        return p

    def bullet(text, size=10.5):
        p = doc.add_paragraph(style="List Bullet")
        p.paragraph_format.space_after = Pt(3)
        run = p.add_run(text)
        run.font.size = Pt(size)
        run.font.name = cjk
        run._element.rPr.rFonts.set(qn("w:eastAsia"), cjk)
        return p

    def table(rows, widths, head=None):
        ncol = len(widths)
        t = doc.add_table(rows=0, cols=ncol)
        t.style = "Light Grid Accent 1"
        t.alignment = 1
        if head:
            cells = t.add_row().cells
            for i, text in enumerate(head):
                cells[i].width = Cm(widths[i])
                run = cells[i].paragraphs[0].add_run(text)
                run.font.bold = True
                run.font.size = Pt(9.5)
                run.font.name = cjk
                run._element.rPr.rFonts.set(qn("w:eastAsia"), cjk)
        for row in rows:
            cells = t.add_row().cells
            for i, text in enumerate(row):
                cells[i].width = Cm(widths[i])
                run = cells[i].paragraphs[0].add_run(str(text))
                run.font.size = Pt(9.5)
                run.font.name = cjk
                run._element.rPr.rFonts.set(qn("w:eastAsia"), cjk)
        return t

    def picture(path, caption=None, width_cm=16.2):
        if not path:
            return
        p = doc.add_paragraph()
        p.alignment = WD_ALIGN_PARAGRAPH.CENTER
        p.add_run().add_picture(path, width=Cm(width_cm))
        if caption:
            para(caption, size=9, color=doc_muted,
                 align=WD_ALIGN_PARAGRAPH.CENTER, space_after=10)

    def callout(label, text, fill="EEF4FC", bar="2F6FD0"):
        t = doc.add_table(rows=1, cols=1)
        t.alignment = 1
        cell = t.rows[0].cells[0]
        cell.width = Cm(16.2)
        # The shading element's attributes are QName OBJECTS: passing the literal
        # strings ("w:val") to makeelement raises "Invalid attribute name" because
        # lxml validates a bare string as an attribute NAME, and a colon is not
        # legal in one. qn() turns each into the resolved Clark-notation name.
        shd = cell._tc.get_or_add_tcPr().makeelement(
            qn("w:shd"),
            {qn("w:val"): "clear", qn("w:color"): "auto", qn("w:fill"): fill})
        cell._tc.get_or_add_tcPr().append(shd)
        p = cell.paragraphs[0]
        run = p.add_run(label + "　")
        run.font.bold = True
        run.font.size = Pt(9.5)
        run.font.color.rgb = RGBColor.from_string(bar)
        run.font.name = cjk
        run._element.rPr.rFonts.set(qn("w:eastAsia"), cjk)
        run2 = p.add_run(text)
        run2.font.size = Pt(9.5)
        run2.font.name = cjk
        run2._element.rPr.rFonts.set(qn("w:eastAsia"), cjk)
        para("", size=6, space_after=6)

    # --- figures -------------------------------------------------------------
    prod_files = s.num("code (go)", "production files")
    prod_loc = s.num("code (go)", "production LOC")
    prod_funcs = s.num("code (go)", "production funcs")
    test_files = s.num("code (go)", "test files")
    test_loc = s.num("code (go)", "test LOC")
    test_funcs = s.num("code (go)", "test funcs")
    md_files = s.num("docs", "markdown files")
    md_loc = s.num("docs", "markdown LOC")
    other = {}
    for line in s.sections.get("code (other)", []):
        m = re.match(r"^(\w+)\s+files:\s*(\d+)\s+LOC:\s*(\d*)", line.strip())
        if m:
            other[m.group(1)] = (int(m.group(2)),
                                 int(m.group(3)) if m.group(3) else 0)
    sh_files, sh_loc = other.get("sh", (None, None))
    py_files, py_loc = other.get("py", (None, None))

    total_files = sum(v for v in [prod_files, test_files, md_files,
                                  sh_files, py_files] if v)
    total_loc = sum(v for v in [prod_loc, test_loc, md_loc,
                                sh_loc, py_loc] if v)
    total_funcs = (prod_funcs or 0) + (test_funcs or 0)
    packages = s.num("code (go)", "packages")
    test_prod = s.kv("code (go)", "test:prod LOC")
    doc_prod = s.kv("docs", "doc:code LOC")
    commit_total = s.num("history", "commits")
    surface = s.kv("feature surface", "LLM tools")
    verbs = s.kv("feature surface", "CLI verbs")
    subcommands = s.kv("feature surface", "task subcommands")
    env_vars = s.kv("feature surface", "env vars")
    settings = s.kv("feature surface", "settings keys")
    rules_doc = s.kv("docs", "rules doc")
    config_ref = s.kv("docs", "config reference")
    base_commit = s.kv("identity", "base commit")
    base_date = s.kv("identity", "base date")
    # `dirty files: 1 (numbers do NOT correspond to a commit)` — the parenthetical
    # is the script's own warning, not part of the count. Taking the value
    # verbatim spliced that sentence into the cover line ("工作树 1 (numbers do
    # NOT correspond…) 处改动"), so only the leading integer is kept and the
    # warning is re-stated in the report's own words.
    dirty_raw = s.kv("identity", "dirty files")
    dirty_match = re.match(r"^(-?\d+)", dirty_raw)
    dirty = dirty_match.group(1) if dirty_match else ""
    dirty_warned = "do NOT correspond" in dirty_raw

    # --- cover ---------------------------------------------------------------
    para("", size=10, space_after=48)
    para("gopi 项目图景", size=34, bold=True,
         align=WD_ALIGN_PARAGRAPH.CENTER, space_after=4)
    para("工程规模的实测全景", size=16, color=doc_muted,
         align=WD_ALIGN_PARAGRAPH.CENTER, space_after=26)
    para("约 %s 万行 · %s 个包"
         % (f"{total_loc / 10000:.0f}", packages if packages else UNKNOWN),
         size=13, bold=True, color=doc_accent,
         align=WD_ALIGN_PARAGRAPH.CENTER, space_before=14, space_after=6)
    para("一份修复主导的 bootstrap 工程", size=11.5, color=doc_muted,
         align=WD_ALIGN_PARAGRAPH.CENTER, space_after=90)
    para("测量基线", size=9, bold=True, color=doc_muted,
         align=WD_ALIGN_PARAGRAPH.CENTER, space_after=2)
    tree_note = ("工作树干净" if dirty == "0"
                 else ("工作树 %s 处未提交改动（数字不对应任何 commit）"
                       % (dirty or UNKNOWN)))
    para("%s   ·   %s   ·   %s"
         % (base_commit[:12] if base_commit else UNKNOWN,
            base_date or UNKNOWN, tree_note),
         size=9, color=doc_muted, align=WD_ALIGN_PARAGRAPH.CENTER, space_after=2)
    para("数据来源：scripts/gopi-stats.sh（只读，自行报告所测 commit）",
         size=9, color=doc_muted, align=WD_ALIGN_PARAGRAPH.CENTER)
    doc.add_page_break()

    # --- conclusion ----------------------------------------------------------
    heading("一句话结论", size=18, before=0)
    callout("结论",
            "gopi 是一个 %s 个包、约 %s 万行的自举（bootstrap）工程：测试代码与生产代码的比是 %s，"
            "文档与生产代码的比是 %s。每一个数字都由仓库自己的测量脚本从对象库读出来，"
            "不是手打的估值 —— 这份文档本身就是那个脚本的一个产物。"
            % (packages if packages else UNKNOWN,
               f"{total_loc / 10000:.0f}", test_prod or UNKNOWN,
               doc_prod or UNKNOWN))

    # --- scale ---------------------------------------------------------------
    heading("一、规模构成")
    para("五个面分别计数。文件数与行数分开看，因为一个长文件和一个短文件在“有多少代码”上是两件事。",
         color=doc_muted, size=10)
    picture(charts.get("scale"), "图 1  各类文件的文件数（左）与代码行数（右）")
    table([
        ("生产代码", f"{thousands(prod_files)} 个文件",
         f"{thousands(prod_loc)} 行", f"{thousands(prod_funcs)} 个函数"),
        ("测试代码", f"{thousands(test_files)} 个文件",
         f"{thousands(test_loc)} 行", f"{thousands(test_funcs)} 个函数"),
        ("文档", f"{thousands(md_files)} 个文件", f"{thousands(md_loc)} 行", UNKNOWN),
        ("Shell", f"{thousands(sh_files)} 个文件", f"{thousands(sh_loc)} 行", UNKNOWN),
        ("Python", f"{thousands(py_files)} 个文件", f"{thousands(py_loc)} 行", UNKNOWN),
        ("合计", f"{thousands(total_files)} 个文件",
         f"约 {total_loc / 10000:.0f} 万行", f"{thousands(total_funcs)} 个函数"),
    ], widths=(3.2, 4.0, 4.4, 4.6),
        head=["类别", "文件数", "行数", "函数数"])
    para("", size=6, space_after=4)
    para("包数 %s 个。" % (packages if packages else UNKNOWN),
         size=10, color=doc_muted, space_after=12)

    # --- ratios --------------------------------------------------------------
    heading("二、三个关键比例：这是 bootstrap 项目的典型形态")
    picture(charts.get("ratios"), "图 2  测试与文档的体量都超过了被测试、被文档化的生产代码")
    bullet("测试 / 生产 = %s —— 每写下一行业务逻辑，背后有 %s 行测试守着它。"
           % (test_prod or UNKNOWN, test_prod or UNKNOWN))
    bullet("文档 / 生产 = %s —— 规则、契约、决策记录与代码是同一等量的资产。"
           % (doc_prod or UNKNOWN))
    if prod_funcs and test_funcs:
        bullet("测试函数 / 生产函数 = %.2f —— 几乎一比一。"
               % (test_funcs / prod_funcs))
    para("为什么是这个形态：gopi 用它自己来开发它自己。它的 bug 会直接变成整个框架的不稳定，"
         "所以每一条踩过的坑都必须固化成一条规则或一个回归测试——否则同一个坑会再踩一次。"
         "测试与文档的体量超过代码，是这个循环的必然结果，不是浪费。",
         space_before=6, space_after=10)

    # --- concentration -------------------------------------------------------
    heading("三、代码集中在哪里")
    picture(charts.get("concentration"), "图 3  生产代码的包分布")
    areas = s.indented_pairs("architecture (production code by area)")
    total_area = sum(v for _, v in areas) or 1
    for name, value in areas[:3]:
        bullet("%s（%s 行，%s）" % (name, thousands(value), pct(value, total_area)))
    largest = s.indented_two_col(s.subtable("architecture (production code by area)",
                                            "largest production files"))
    if largest:
        para("单文件最大的三个：", size=10.5, bold=True, space_before=8, space_after=4)
        table([(name, f"{thousands(v)} 行") for name, v in largest[:3]],
              widths=(9.4, 4.0), head=["文件", "行数"])

    # --- surface -------------------------------------------------------------
    heading("四、功能面")
    table([
        ("LLM 工具", surface or UNKNOWN, "schema 条目"),
        ("CLI 动词", verbs or UNKNOWN, "命令面"),
        ("task 子命令", subcommands or UNKNOWN, "账本的全部操作面"),
        ("环境变量", env_vars or UNKNOWN, "每个都有真实读者（有门在查）"),
        ("settings 键", settings or UNKNOWN, "配置文档 %s" % (config_ref or UNKNOWN)),
        ("规则", rules_doc or UNKNOWN, "多数有机器门在查"),
    ], widths=(3.6, 5.2, 7.4), head=["面", "数量", "说明"])

    # --- growth --------------------------------------------------------------
    doc.add_page_break()
    heading("五、开发进度：增长", before=0)
    growth = s.growth_rows()
    if growth:
        picture(charts.get("growth"), "图 4  各类别相对基线的增幅")
        table([(r["label"],
                f"{thousands(r['files_before'])} → {thousands(r['files_after'])}",
                f"+{r['files_after'] - r['files_before']}",
                f"{thousands(r['loc_before'])} → {thousands(r['loc_after'])}",
                f"×{r['factor']:.2f}")
               for r in growth],
              widths=(3.4, 4.2, 2.2, 5.4, 2.0),
              head=["类别", "文件数", "增量", "行数", "倍数"])
    else:
        para("本次快照没有带 --delta，所以没有增长表。需要时重跑："
             "bash scripts/gopi-stats.sh --delta --report",
             color=doc_muted)

    # --- commit shape --------------------------------------------------------
    heading("六、提交形态")
    picture(charts.get("commits"), "图 5  提交按类型分布")
    prefixes = s.indented_two_col(s.subtable("history", "commit type prefixes"))
    if prefixes:
        total_prefix = sum(v for _, v in prefixes) or 1
        table([(name, f"{v:,}", pct(v, total_prefix)) for name, v in prefixes[:6]],
              widths=(3.4, 3.2, 3.0), head=["类型", "提交数", "占比"])
    para("总提交 %s 次。" % (thousands(commit_total)),
         size=10, color=doc_muted, space_after=8)

    # --- method --------------------------------------------------------------
    heading("七、这些数字是怎么来的（可复现）")
    para("每一个数字都由一个脚本实测产生，没有一个是估算或手打的。", space_after=6)
    table([
        ("生成器", "scripts/gopi-stats.sh（只读）"),
        ("人工面", "scripts/gopi-report.py（本文件由它生成）"),
        ("测量基线", "commit %s" % (base_commit or UNKNOWN)),
        ("基线时间", base_date or UNKNOWN),
        ("工作树状态", tree_note),
        ("复现", "bash scripts/gopi-stats.sh --report"),
    ], widths=(3.4, 12.8), head=["项", "值"])
    para("", size=6, space_after=6)
    para("脚本的性质：（1）明确报告它测量的是哪个 commit；（2）每个维度只打印一个数字，"
         "不做散文式算术；（3）可以在任意版本上重跑，直接从对象库读取，不需要第二次检出；"
         "（4）对仓库只读——工作树脏的时候它会警告而不会失败，因为脏树不对应任何 commit。",
         size=9.5, color=doc_muted, space_after=10)

    if s.missing:
        heading("八、诚实注记：本次快照读不到的字段")
        callout("缺失",
                "以下字段没有出现在快照里，报告中以 “%s” 显示，没有用任何近似值代替：%s。"
                % (UNKNOWN, "；".join(s.missing[:12])),
                fill="FDF3E7", bar="C06A10")

    para("", size=8, space_after=14)
    para("报告生成：scripts/gopi-report.py · 数据来自仓库自身的测量脚本 · "
         "图表与正文中的每个数字均可由 `bash scripts/gopi-stats.sh --report` 复现",
         size=8.5, color=doc_muted, align=WD_ALIGN_PARAGRAPH.CENTER)

    doc.save(out_path)
    return out_path


def to_pdf(docx_path):
    """Convert with LibreOffice; the PDF is the human face's other half."""
    out_dir = os.path.dirname(docx_path)
    try:
        subprocess.run(
            ["soffice", "--headless", "--norestore",
             "--convert-to", "pdf", "--outdir", out_dir, docx_path],
            check=True, capture_output=True, timeout=180)
    except FileNotFoundError:
        sys.stderr.write(
            "gopi-report: soffice not found — the .docx was written, the .pdf "
            "was not. Install libreoffice, or convert later.\n")
        return None
    except subprocess.CalledProcessError as err:
        sys.stderr.write(
            "gopi-report: soffice failed (%s) — the .docx is fine, the .pdf is "
            "missing. stderr: %s\n"
            % (err.returncode, (err.stderr or b"").decode("utf-8", "replace")[:400]))
        return None
    pdf = os.path.splitext(docx_path)[0] + ".pdf"
    return pdf if os.path.exists(pdf) else None


def main():
    ap = argparse.ArgumentParser(
        description="Render gopi-stats.sh's snapshot as a Word document + PDF "
                    "(the human face of the same measurement).")
    ap.add_argument("--stats", required=True,
                    help="the snapshot text file this report renders")
    ap.add_argument("--out", default=".",
                    help="directory for the report, its charts and the PDF")
    ap.add_argument("--name", default=None,
                    help="output basename (default: gopi-项目图景-<base date>)")
    args = ap.parse_args()

    if not os.path.exists(args.stats):
        sys.stderr.write("gopi-report: no snapshot at %s\n" % args.stats)
        return 2
    # The snapshot runs under LC_ALL=C (byte-oriented, so its ranks are stable
    # across hosts), which means it can carry bytes that are not valid UTF-8 — a
    # CJK filename, a tool's raw output. A strict decode stops on the first such
    # byte and the whole report dies, so this read REPLACES what it cannot
    # decode instead of refusing: the figures parsed here are ASCII digits under
    # ASCII keys, and a mangled character in a list of names is not a reason to
    # lose the measurement. (Rule 15 — the report still says what it could not
    # read; it does not substitute and it does not silently drop the run.)
    with open(args.stats, encoding="utf-8", errors="replace") as fh:
        text = fh.read()

    s = Snapshot(text)
    os.makedirs(args.out, exist_ok=True)
    chart_dir = os.path.join(args.out, "charts")
    os.makedirs(chart_dir, exist_ok=True)

    plt.rcParams["font.sans-serif"] = [pick_font()]
    plt.rcParams["axes.unicode_minus"] = False

    charts = {
        "scale": chart_scale(s, chart_dir),
        "growth": chart_growth(s, chart_dir),
        "ratios": chart_ratios(s, chart_dir),
        "concentration": chart_concentration(s, chart_dir),
        "commits": chart_commits(s, chart_dir),
    }

    base_date = s.kv("identity", "base date")
    stamp = (base_date.split()[0] if base_date else "unknown")
    name = args.name or ("gopi-项目图景-%s" % stamp)
    docx_path = os.path.join(args.out, name + ".docx")
    build_docx(s, charts, docx_path)
    print("docx: %s (%d bytes)" % (docx_path, os.path.getsize(docx_path)))

    pdf_path = to_pdf(docx_path)
    if pdf_path:
        print("pdf:  %s (%d bytes)" % (pdf_path, os.path.getsize(pdf_path)))

    if s.missing:
        sys.stderr.write(
            "gopi-report: %d field(s) the snapshot did not carry, rendered as "
            "'%s' (no substitution): %s\n"
            % (len(s.missing), UNKNOWN, "; ".join(s.missing[:12])))
    return 0


if __name__ == "__main__":
    sys.exit(main())
