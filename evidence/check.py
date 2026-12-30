#!/usr/bin/env python3
"""Looks for secrets and private words in the files to publish and in all of the
history. Prints names and counts, never a value. Exit code 1 if it finds any.

usage: evidence/check.py            check the files git would publish, and every commit
       evidence/check.py --redact   copy stdin to stdout with each value as [removed]

The values come from files outside the repo: ~/.config/akuda/r2.env, the test
buckets' keys next to it,
~/.config/akuda/private-words (lines NAME=VALUE), the virtax API key and state in
~/virtax-one, the same of the test servers in ~/.config/akuda/servers, and this
user's SSH keys.
"""
import os, re, subprocess, sys
from pathlib import Path

home = Path.home()

def values():
    found = {}
    def add(name, value):
        value = value.strip().strip("'\"")
        if len(value) >= 8:
            found[name] = value.encode()
    def pairs(path, wanted=None):
        for line in path.read_text().splitlines():
            name, eq, value = line.removeprefix("export ").partition("=")
            if eq and (wanted is None or name in wanted):
                yield name, value
    for name, value in pairs(home / ".config/akuda/r2.env"):
        if name in ("R2_KEY_ID", "R2_SECRET"):
            add(name, value)
        if name == "R2_ENDPOINT":
            add("R2 account ID", re.search(r"//([0-9a-f]{32})\.", value)[1])
    for bucket in ("lock", "copy"): # the test buckets
        path = home / f".config/akuda/test-{bucket}.env"
        if path.exists():
            for name, value in pairs(path, ("R2_KEY_ID", "R2_SECRET")):
                add(f"{name} of the {bucket} test bucket", value)
    for name, value in pairs(home / ".config/akuda/private-words"):
        add(name, value)
    if os.environ.get("VIRTAX_API_KEY"):
        add("virtax API key", os.environ["VIRTAX_API_KEY"])
    else:
        sys.exit("VIRTAX_API_KEY is not set, so the check would miss it")
    # Every long line of a key file: PEM bodies and tokens.
    n = 0
    keys = [p for p in (home / "virtax-one/.virtax-state").rglob("*") if p.is_file()]
    keys += [p for p in (home / ".config/akuda/servers").rglob("*") if p.is_file()]
    keys += [p for p in (home / ".ssh").glob("*") if p.is_file() and b"PRIVATE KEY" in p.read_bytes()]
    for path in keys:
        text = path.read_text(errors="ignore")
        for word in re.findall(r"[A-Za-z0-9+/=_.-]{32,}", text):
            if not re.fullmatch(r"-+|=+", word):
                n += 1
                found[f"key material {n}"] = word.encode()
    for need in ("R2_KEY_ID", "R2_SECRET", "R2 account ID", "email"):
        if need not in found:
            sys.exit(f"no value for {need}, so the check would miss it")
    return found

# What a secret of another kind looks like.
SHAPES = {
    "private key block": rb"-----BEGIN [A-Z ]*PRIVATE KEY-----",
    "AWS key ID": rb"\b(?:AKIA|ASIA)[0-9A-Z]{16}\b",
    "GitHub token": rb"\b(?:gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{30,})",
    "API key sk-": rb"\bsk-[A-Za-z0-9_-]{20,}",
    "JWT": rb"\beyJ[A-Za-z0-9_-]{15,}\.eyJ[A-Za-z0-9_-]{15,}",
    "Google key": rb"\bAIza[0-9A-Za-z_-]{35}",
    "R2 account in a URL": rb"[0-9a-f]{32}\.r2\.cloudflarestorage",
    "password in a URL": rb"://[^/\s:@\"'$<{%]+:(?!(?:PASSWORD|\[removed\])@)[^/\s:@\"'$<{%]{6,}@",
    "consumer email address": rb"[A-Za-z0-9._%+-]+@(?:gmail|outlook|hotmail|yahoo|icloud|proton)[a-z.]*\.[a-z]+",
}

# File versions in the history that look like a secret, were read, and are none. By their
# exact content, so nothing else is let through, and known values are still looked for.
REVIEWED = {
    "188e8a8990": "test/virtax/agent.py: the pattern with which it looks for passwords",
}

def git(*args, stdin=None):
    return subprocess.run(["git", *args], input=stdin, capture_output=True, check=True).stdout

def scan(blobs, secrets):
    hits = {}
    for where, data in blobs:
        for name, value in secrets.items():
            if value in data:
                hits.setdefault("key material" if name.startswith("key material") else name, set()).add(where)
        for name, shape in SHAPES.items():
            if where.startswith(tuple("blob " + b for b in REVIEWED)):
                continue
            if re.search(shape, data):
                hits.setdefault("looks like: " + name, set()).add(where)
    return hits

def main():
    secrets = values()
    if sys.argv[1:] == ["--redact"]:
        for line in sys.stdin.buffer:
            for value in secrets.values():
                line = line.replace(value, b"[removed]")
            sys.stdout.buffer.write(line)
            sys.stdout.buffer.flush()
        return
    os.chdir(git("rev-parse", "--show-toplevel").decode().strip())
    names = [n for n in git("ls-files", "-z", "--cached", "--others", "--exclude-standard").decode().split("\0") if n and os.path.isfile(n)]
    files = [(n, Path(n).read_bytes()) for n in names]
    objects = []
    for line in git("rev-list", "--objects", "--all", "--reflog").decode().splitlines():
        sha, _, path = line.partition(" ")
        kind = git("cat-file", "-t", sha).decode().strip()
        if kind in ("blob", "commit", "tag"):
            objects.append((f"{kind} {sha[:10]} {path}".strip(), git("cat-file", kind, sha)))

    # The search itself must work: hide a value and find it.
    assert scan([("probe", b"x" + secrets["R2_SECRET"] + b"x")], secrets), "the search is broken"

    bad = 0
    print(f"searching for {len(secrets)} known values and {len(SHAPES)} shapes of secrets")
    for title, blobs in ((f"{len(files)} files", files), (f"{len(objects)} commits and file versions in the history", objects)):
        hits = scan(blobs, secrets)
        for name in ("R2_KEY_ID", "R2_SECRET", "R2 account ID", "virtax API key", "email", "key material"):
            print(f"  {title}: {name}: {len(hits.get(name, ()))}")
        shapes = {n: w for n, w in hits.items() if n.startswith("looks like")}
        print(f"  {title}: other things that look like a secret: {sum(map(len, shapes.values()))}")
        for name, where in hits.items():
            bad += 1
            for w in sorted(where)[:20]:
                print(f"    FOUND {name} in {w}")
    authors = sorted(set(git("log", "--all", "--format=%ae%n%ce").decode().split()))
    print("  addresses of authors and committers: " + ", ".join(authors))
    print("CHECK " + ("FAILED" if bad else "PASS"))
    sys.exit(1 if bad else 0)

main()
