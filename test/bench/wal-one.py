"""wal-one.py NAME ADDRESS PUSHES LOG PACKETS: where the time of each push went.

PUSHES has a line for each push: SEGMENT SECONDS USER SYSTEM code 0. LOG is the
gateway's. PACKETS is tcpdump's, between the machine and the gateway and between the
gateway and the bucket. Only lengths of time are compared across clocks."""
import json, re, sys
from datetime import datetime
name, address, pushes, log, packets = sys.argv[1:]
stamp = lambda t: datetime.fromisoformat(re.sub(r"(\.\d{6})\d*Z", r"\1+00:00", t)).timestamp()
requests = {}
for line in open(log):
    r = json.loads(line)
    segment = re.search(r"wal_005/([0-9A-F]{24})", r["object"])
    if segment:
        end = stamp(r["time"]); requests.setdefault(segment[1], []).append((end - r["ms"] / 1000, end, r["action"], r["status"], r["bytes_in"]))
sent = {"in": [], "out": []} # to the gateway, and from it to the bucket
for line in open(packets, errors="replace"):
    m = re.match(r"([\d.]+) \S+ +(In|Out) +IP (\S+)\.(\d+) > (\S+)\.(\d+): tcp (\d+)", line)
    if m and int(m[7]) > 0:
        if m[3] == address and m[6] == "9000" and m[2] == "In": sent["in"].append((float(m[1]), int(m[7])))
        if m[6] == "443" and m[2] == "Out": sent["out"].append((float(m[1]), int(m[7])))
rows, shown = [], False
for line in open(pushes):
    segment, real, user, system, *_ = line.split()
    asked = sorted(requests.get(segment, []))
    # A file over 20 MB goes up in parts, with a request before and after them.
    upload = [r for r in asked if r[2] not in ("get_object", "head_object")]
    asked = [r for r in asked if r not in upload]
    if not upload: print(f"      {segment}: no upload in the log"); continue
    start, end, size = upload[0][0], max(r[1] for r in upload), sum(r[4] for r in upload)
    begin = asked[0][0] if asked else start
    if not shown:
        shown = True; print("      the requests of the first push, with ms and status: " + ", ".join(f"{a} {round((e - b) * 1000)} {s}" for b, e, a, s, _ in asked + upload))
    last = lambda way: max((t for t, n in sent[way] if start <= t <= end and n > 100), default=None)
    first = min((t for t, n in sent["in"] if start - .002 <= t <= end and n > 1000), default=start)
    into, out = last("in"), last("out")
    rows.append({
        "whole push": float(real), "questions, whether the object exists": sum(b - a for a, b, *_ in asked),
        "compress, encrypt and sign, between the questions and the upload": start - begin - sum(b - a for a, b, *_ in asked),
        "upload: until the machine has sent all": (into or end) - start, "upload: until the gateway has sent all, after that": max(0, (out or end) - (into or end)),
        "upload: the bucket's answer, after that": end - max(out or end, into or end),
        "start and end of the programs" + ("" if asked else ", compress, encrypt and sign"): float(real) - (end - begin), "CPU of the machine, within all that": float(user) + float(system), "MB": size / 1e6, "requests": len(upload), "asked": len(asked)})
if not rows: sys.exit("no push was measured")
median = lambda k: (lambda v: (v[(len(v) - 1) // 2] + v[len(v) // 2]) / 2)(sorted(r[k] for r in rows))
print(f"      {name}: {median('MB'):.1f} MB in the bucket for each, {median('asked'):.0f} questions before it, {median('requests'):.0f} requests for the upload")
total = median("whole push")
for key in [k for k in rows[0] if k not in ('MB', 'requests', 'asked') and (rows[0]['asked'] or not re.match('questions|compress', k))]:
    v = sorted(r[key] * 1000 for r in rows)
    print(f"RESULT  push of {name}, {key}: median {median(key) * 1000:.0f} ms, from {v[0]:.0f} to {v[-1]:.0f}, {len(rows)} runs")
    if key != "whole push": print(f"        {100 * median(key) / total:.0f} % of the push")
