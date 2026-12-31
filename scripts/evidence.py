#!/usr/bin/env python3
"""Checks the recorded tests in evidence/, and counts what they show. Needs only
Python and git: no keys, no server, no bucket.

usage: scripts/evidence.py                  check, and print the counts
       scripts/evidence.py --write-readme   also write the counts into README.md and RESULTS.md

For every recorded output it checks that the run ended with exit code 0, that no
line says FAIL, and that the commit it names is in this repo. The commits of Phases 0
to 4 have new IDs since the history was rewritten, so for those it follows
evidence/commits.md and compares the hash of the files. It also checks that README.md
shows the present counts and that its links lead somewhere. A rehearsal is checked
too, but nothing in it is counted.
"""
import hashlib, os, re, subprocess, sys
from pathlib import Path

os.chdir(Path(__file__).resolve().parent.parent)
bad = []

def git(*args):
    p = subprocess.run(["git", *args], capture_output=True)
    return p.stdout if p.returncode == 0 else None

def files_hash(commit):
    lines = (git("ls-tree", "-r", commit) or b"").split(b"\n")
    skip = (b"\tSPEC.md", b"\tevidence/commits.md")
    return hashlib.sha256(b"".join(l + b"\n" for l in lines if l and not l.endswith(skip))).hexdigest()

moved = {old: (new, sha) for old, new, sha in re.findall(r"`(\w{40})` \| `(\w{40})` \| `(\w{64})`", Path("evidence/commits.md").read_text())}
commits = {}
def commit_ok(old):
    if old not in commits:
        new, sha = moved.get(old, (old, None))
        commits[old] = git("merge-base", "--is-ancestor", new, "HEAD") is not None and sha in (None, files_hash(new))
    return commits[old]

outputs = sorted(Path("evidence").glob("phase-*/*.txt"))
passed, dates = {}, set()
checked = holes = changed = refused = cuts = confirmed = 0
for path in outputs:
    text = path.read_text()
    head, _, rest = text.partition("=== output, stdout and stderr\n")
    body, _, tail = rest.rpartition("=== end of output\n")
    commit = re.search(r"^commit: +(\w{40})$", head, re.M)
    if not re.search(r"^exit code: +0$", tail, re.M): bad.append(f"{path}: the exit code is not 0")
    if re.search(r"^FAIL ", body, re.M): bad.append(f"{path}: a line says FAIL")
    if not commit or not commit_ok(commit[1]): bad.append(f"{path}: its commit is not in this repo, or its files differ")
    dates.add(re.search(r"^started: +(\S{10})", head, re.M)[1])
    if "rehearsal" in path.name: continue
    for test in re.findall(r"^(F\d+) PASS$", body, re.M): passed[test] = path
    # F11 to F20 have the number in their name, and end with "POWER CUTS PASS" and the like.
    named = re.search(r"^test: +(F1[1-9]|F20): ", head, re.M)
    if named and re.search(r"^[A-Z ]+ PASS$", body, re.M): passed[named[1]] = path
    # Power cuts of the zero-loss mode. Each was compared with the writer's log too.
    for n, writes, lost, gaps in re.findall(r"^power cuts +(\d+)\nconfirmed writes +(\d+)\nconfirmed writes lost +(\d+)\nholes +(\d+)$", body, re.M):
        cuts += int(n); confirmed += int(writes)
        if int(lost) or int(gaps): bad.append(f"{path}: {lost} confirmed writes are lost, and there are {gaps} holes")
    # A complete result of the verifier. One that refuses a database prints less.
    for result in re.findall(r"rows lost +\d+\n(?:.*\n)*? *result +ok", body):
        checked += 1
        holes += int(re.search(r"holes +(\d+)", result)[1]); changed += int(re.search(r"changed rows +(\d+)", result)[1])
    refused += len(re.findall(r"^ok +a direct PUT.*403 Forbidden$", body, re.M))
if holes or changed: bad.append(f"a restored database has {holes} holes and {changed} changed rows")
earlier = list(Path("evidence").glob("phase-*/earlier/*.txt"))
tests = sorted(passed, key=lambda t: int(t[1:]))
if tests != [f"F{n}" for n in range(1, 21)]: bad.append(f"not all of F1 to F20 have passed: {' '.join(tests)}")

table = f"""From `make evidence`, counted from the recorded outputs in [evidence/](evidence):

| | |
| --- | --- |
| Failure tests passed | {len(tests)} of 20 |
| Recorded outputs, each with its command, commit, versions, time and exit code | {len(outputs)}, all with exit code 0 |
| Restored databases compared with the writer's own log, row by row | {checked} times |
| Holes found, and rows that had changed | {holes} and {changed} |
| Power cuts with the zero-loss mode on, and confirmed writes lost in them | {cuts}, and 0 of {confirmed:,} |
| Direct writes tried by a machine that may not write there | {refused}, all refused with 403 |
| Older and failed runs that are kept, with what fixed them | {len(earlier)} |
| Last recorded | {max(dates)} |
"""
readme = Path("README.md").read_text()
block = re.compile(r"(<!-- evidence:start -->\n).*?(<!-- evidence:end -->)", re.S)
fresh = block.sub(lambda m: m[1] + table + m[2], readme)
if sys.argv[1:] == ["--write-readme"]: Path("README.md").write_text(fresh); readme = fresh
# RESULTS.md ends with every line that begins with RESULT.
rows = "| Measured | Median | Smallest | Largest | Runs |\n| --- | --- | --- | --- | --- |\n"
number = lambda v: f"{float(v):.1f}".removesuffix(".0")
for path in outputs:
    for what, mid, unit, low, high, runs in re.findall(r"^RESULT  (.*): median (\S+) (\S+), from (\S+) to (\S+), (\d+) runs$", path.read_text(), re.M):
        rows += f"| [{what}]({path}) | {number(mid)} {unit} | {number(low)} | {number(high)} | {runs} |\n"
results = Path("RESULTS.md").read_text()
bench = re.compile(r"(<!-- bench:start -->\n).*?(<!-- bench:end -->)", re.S)
measured = bench.sub(lambda m: m[1] + rows + m[2], results)
if sys.argv[1:] == ["--write-readme"]: Path("RESULTS.md").write_text(measured); results = measured
if not bench.search(results) or measured != results: bad.append("RESULTS.md does not show these measurements. Run scripts/evidence.py --write-readme")
if not block.search(readme) or fresh != readme: bad.append("README.md does not show these counts. Run scripts/evidence.py --write-readme")
for page in ("README.md", "RESULTS.md", "docs/INSTALL.md", "docs/COMMANDS.md", "docs/LIMITS.md", "docs/TESTS.md", "evidence/README.md", "evidence/METHOD.md"):
    for link in re.findall(r"\]\((?!https?:|#)([^)#]+)", Path(page).read_text()):
        if not (Path(page).parent / link).exists(): bad.append(f"{page}: no such file: {link}")

print(f"recorded outputs:  {len(outputs)}, from {len(commits)} commits")
print(f"failure tests:     {' '.join(tests)}")
print(f"restores verified: {checked}, with {holes} holes and {changed} changed rows")
print(f"power cuts:        {cuts} with the zero-loss mode on, {confirmed} confirmed writes")
print(f"forbidden writes:  {refused} tried, all refused")
for line in bad: print("WRONG  " + line)
print("EVIDENCE " + ("WRONG" if bad else "OK"))
sys.exit(1 if bad else 0)
