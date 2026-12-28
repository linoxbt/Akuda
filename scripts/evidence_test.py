#!/usr/bin/env python3
"""Checks that scripts/evidence.py notices bad results. Each case changes one recorded
output in a copy of the repo, lets the check write its counts, and expects it to fail.
"""
import re, shutil, subprocess, sys, tempfile
from pathlib import Path

root = Path(__file__).resolve().parent.parent
failed = 0

def check(name, want, *change):
    """change is (pattern, replacement), made once in the last output that has it."""
    global failed
    with tempfile.TemporaryDirectory() as tmp:
        copy = Path(tmp) / "repo"
        subprocess.run(["git", "clone", "-q", "--no-hardlinks", str(root), str(copy)], check=True)
        for part in ("evidence", "scripts"): shutil.copytree(root / part, copy / part, dirs_exist_ok=True)
        for page in ("README.md", "RESULTS.md"): shutil.copy(root / page, copy / page)
        if change:
            files = [p for p in sorted(copy.glob("evidence/phase-*/*.txt")) if re.search(change[0], p.read_text(), re.M)]
            files[-1].write_text(re.sub(change[0], change[1], files[-1].read_text(), count=1, flags=re.M))
        run = lambda *args: subprocess.run([sys.executable, "scripts/evidence.py", *args], cwd=copy, capture_output=True, text=True)
        run("--write-readme"); got = run()
        ok = got.returncode == (1 if want else 0) and (not want or re.search("^WRONG .*" + want, got.stdout, re.M))
        print(("ok    " if ok else "FAIL  ") + name)
        if not ok: failed = 1; print(got.stdout + got.stderr)

check("the recorded outputs as they are", "")
check("a result with 3 holes", "holes", r"^( *holes +)0$", r"\g<1>3")
check("a result with 2 changed rows", "changed", r"^( *changed rows +)0$", r"\g<1>2")
check("a line that says FAIL", "FAIL", r"^ok    ", "FAIL  ")
check("an exit code that is not 0", "exit code", r"^(exit code: +)0$", r"\g<1>1")
sys.exit(failed)
