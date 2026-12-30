#!/usr/bin/env python3
"""Breaks safety rules of the zero-loss mode on purpose, one at a time, in a copy of the
code, and shows that a test notices each. The code here is not changed."""
import subprocess, sys, tempfile
RULES = [
    ("a receiver starts although a takeover has begun", "internal/standby/receiver.go",
     "} else if fenced {\n\t\treturn ErrFenced", "} else if fenced && false {\n\t\treturn ErrFenced", "./internal/standby", "TestFenceStopsEveryLaterReceiver"),
    ("a takeover goes on although the receiver still lives", "internal/standby/takeover.go",
     "receiver, err := p.lock(receiverLock, lockPatience)\n\tif err != nil {", "receiver, err := p.lock(receiverLock, lockPatience)\n\tif err != nil && false {", "./internal/standby", "TestFenceFailsWhileAReceiverLives"),
    ("a takeover is allowed although commits did not wait for this server", "internal/policy/policy.go",
     "case current == follows && waits != follows:", "case current == follows && waits != follows && false:", "./internal/policy", "TestMayTakeOver"),
    ("the standby gets WAL that is not complete while it still arrives", "internal/policy/policy.go",
     "case partial && stopped:", "case partial:", "./internal/policy", "TestReceivedFile"),
    ("the keeper deletes WAL that the standby still needs", "internal/standby/keeper.go",
     "if place(name) < place(keep) {", "if place(name) <= place(keep) {", "./internal/standby", "TestKeeperSleepsAndKeepsWhatIsNeeded"),
    ("a fork is not recognised, so it would stay with the receiver's settings", "cmd/akuda-guest/service.go",
     "was.Machine != now.Machine && now.Own == nil", "was.Machine == now.Machine && now.Own == nil", "./cmd/akuda-guest", "TestIsCopy"),
    ("a changed record in the bucket is believed when it says that commits waited", "internal/store/signed.go",
     "\tdefault:\n\t\t// Not signed itself.", "\t}\n\tswitch {\n\tdefault:\n\t\t// Not signed itself.", "./internal/store", "TestZeroLossIsKeptAndNotBelievedInAChangedRecord"),
    ("a receiver that has not answered for long counts as one that confirms", "internal/zeroloss/zeroloss.go",
     "s.Heard != nil && *s.Heard < 6", "s.Heard != nil", "./internal/zeroloss", "TestConfirms"),
    ("a second server that was itself held up takes its own pause for the first one's silence", "internal/policy/silence.go",
     "&& s.Unanswered >= int(needed.Seconds()*4*3/4)", "&& s.Unanswered >= 0", "./internal/policy", "TestServerGone"),
    ("a second server takes over by itself although the first one answers", "internal/standby/auto.go",
     "p.since, p.seen, p.unanswered = time.Now(), true, 0", "p.seen = true", "./internal/standby", "TestPulse"),
]
run = lambda *a, cwd=None: subprocess.run(a, cwd=cwd, capture_output=True, text=True)
missed = 0
with tempfile.TemporaryDirectory() as t:
    run("git", "worktree", "add", "--detach", t + "/w", "HEAD").check_returncode(); w = t + "/w"
    try:
        for what, file, right, wrong, package, test in RULES:
            code = open(f"{w}/{file}").read()
            if code.count(right) != 1: print(f"FAIL  {file} has changed: {right!r}"); missed += 1; continue
            go = lambda: run("go", "test", "-count=1", "-run", f"^{test}$", "-v", package, cwd=w)
            good = go(); open(f"{w}/{file}", "w").write(code.replace(right, wrong)); bad = go(); open(f"{w}/{file}", "w").write(code)
            passed, noticed = f"--- PASS: {test}" in good.stdout, f"--- FAIL: {test}" in bad.stdout
            print(f"broken: {what}\n      {file}: {right.splitlines()[-1].strip()}   ->   {wrong.splitlines()[-1].strip()}\n      {test} before: {'passes' if passed else 'does not pass'}")
            for line in [l.strip() for l in bad.stdout.splitlines() if "_test.go:" in l][:2]: print("      " + line)
            print(("ok    " if passed and noticed else "FAIL  ") + f"{test} notices it: {'yes' if noticed else 'no'}"); missed += not (passed and noticed)
            if not noticed: print(bad.stdout[-800:], bad.stderr[-800:])
    finally: run("git", "worktree", "remove", "--force", w)
print(f"RESULT  {len(RULES)} rules broken, {len(RULES) - missed} noticed"); print("BROKEN RULES " + ("FAIL" if missed else "PASS")); sys.exit(missed > 0)
