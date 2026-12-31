#!/usr/bin/env python3
"""Draws the README's pictures from the recorded outputs, as text in a terminal
window. Every line is a line of the recording; "..." marks what is left out.

usage: scripts/pictures.py            writes docs/recovery.svg, docs/fork.svg and docs/takeover.svg
"""
import os
from html import escape
from pathlib import Path

os.chdir(Path(__file__).resolve().parent.parent)
WIDTH, LINE, CHAR, COLUMNS = 940, 21, 8.45, 106

def lines(path, *starts):
    """The first line that begins with each of `starts`, in order, or None for a gap."""
    text, at = Path(path).read_text().split("\n"), 0
    for start in starts:
        if start is None: yield "..."; continue
        at = next(i for i in range(at, len(text)) if text[i].strip().startswith(start))
        yield text[at] if len(text[at]) <= COLUMNS else text[at][:COLUMNS - 3].rstrip() + "..."

def colour(line):
    s = line.strip()
    if s.startswith("$"): return "#79c0ff"
    if s.endswith("PASS") or s.startswith("ok"): return "#7ee787"
    if s.startswith(("rows lost", "confirmed writes lost", "from the cut", "seconds lost", "holes", "all, from")): return "#ffd479"
    return "#8b949e" if s == "..." or s.startswith("---") else "#e6edf3"

def draw(name, title, label, rows):
    height = 58 + LINE * len(rows) + 14
    out = [f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {WIDTH} {height}" width="{WIDTH}" height="{height}" role="img" aria-label="{escape(label, quote=True)}">',
           f'<rect width="{WIDTH}" height="{height}" rx="10" fill="#0d1117" stroke="#30363d"/>',
           f'<text x="22" y="28" font-family="system-ui,sans-serif" font-size="14" font-weight="600" fill="#e6edf3">{escape(title)}</text>',
           f'<line x1="0" x2="{WIDTH}" y1="42" y2="42" stroke="#30363d"/>',
           '<g font-family="ui-monospace,SFMono-Regular,Menlo,Consolas,\'DejaVu Sans Mono\',monospace" font-size="14">']
    for i, row in enumerate(rows):
        # textLength keeps the columns straight, whatever font there is.
        indent = len(row) - len(row.lstrip()); text = row.strip()
        out.append(f'<text x="{22 + indent * CHAR:.1f}" y="{66 + i * LINE}" fill="{colour(row)}" xml:space="preserve" textLength="{len(text) * CHAR:.1f}" lengthAdjust="spacingAndGlyphs">{escape(text)}</text>')
    Path("docs", name).write_text("\n".join(out + ["</g>", "</svg>"]) + "\n")

F8 = "evidence/phase-10/f8-part-"
draw("recovery.svg", "F8: the server is deleted, and a brand-new one takes over", "The recorded output of F8: the server and its disk are deleted, and the database is restored on a new server with 6.26 seconds lost and 0 holes",
     [*lines(F8 + "1.txt", "$ gcloud compute instances delete", "ok    servers named", "ok    disks named", None, "10645 rows confirmed"), "...",
      *lines(F8 + "2.txt", "$ gcloud compute instances create", None, "$ akuda restore shop --latest", None, "recovery has ended", "verified,", "recovery 33", None,
             "newest confirmed", "newest restored", "rows lost", "seconds lost", "holes", None, "all, from no server", None, "F8 PASS")])
draw("fork.svg", "F2: a fork under load tries to write to its parent's backups", "The recorded output of F2: the fork's writes to its parent's archive are refused with 403, and the parent is restored with 0 rows lost and 0 holes",
     list(lines("evidence/phase-10/f2.txt", "$ akuda fork", "ok    akuda fork", "machine", None, "--- the fork tries to write", "$ akuda-wal push", "ok    exit code: 1", None, "ok    a direct PUT of a new", "ok    a direct PUT over",
                "what the gateway logged", "2 get_object", "2 put_object", None, "ok    writes from the fork", None, "ok    akuda restore --latest, of the parent", None, "rows lost", "seconds lost", "holes", None, "F2 PASS")))
draw("takeover.svg", "F11: the first server loses its power, and the second one takes over by itself", "The recorded output of F11: the power of the first server is cut 13 times, the second server takes over without a command, and 0 of 6958 confirmed writes are lost",
     list(lines("evidence/phase-11/auto-cuts-1.txt", "watching the first server", "10.132.0.44 has not answered for 2.0 s", "10.132.0.44 has not answered for 6.0 s", "from now on this server confirms nothing", "the standby has everything", "zl-cut-1 runs on this server", None,
                "--- all rounds", "power cuts", "confirmed writes", "confirmed writes lost", "holes", "from the cut to the first new write", "POWER CUTS PASS")))
