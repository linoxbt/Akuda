#!/usr/bin/env python3
"""Follows the steps of docs/INSTALL.md on a server, as a person would: it opens a
terminal there with ssh, pastes each command block and answers the questions.

usage: readme.py LOG ITEM... -- SSH-ARGUMENTS...

An ITEM is one of these, done in order in one shell:
  step:N      all of step N's block
  step:N:L    only line L of it
  line        the one-line install of README.md
  readme:N    the Nth `akuda restore` of README.md. README_FROM replaces its example address
  here:CMD    a command on this computer, and a failure ends the run
  type:CMD    a command in the terminal that is not in the README; it is marked

Answers come from the environment: R2_ENDPOINT, R2_BUCKET, R2_KEY_ID, R2_SECRET.
README_AT replaces the example time after --at. README_BEFORE_KIT is a command to
run here before the question about the recovery kit is answered. A password in a
connection is written to LOG.passwords and shown as [removed].
README_BRANCH clones that branch in place of main, to test it before it is merged.
Stops at the first command that fails.
"""
import os, pty, re, select, subprocess, sys, time

log, args = sys.argv[1], sys.argv[2:]
items, ssh = args[:args.index("--")], args[args.index("--") + 1:]
env = os.environ
blocks = dict(re.findall(r"^\*\*(\d)\. .*?```bash\n(.*?)```", open("docs/INSTALL.md").read().split("## Quick start")[1], re.M | re.S))
QUESTIONS = [
    (r"R2 endpoint, [^\n]*: $", lambda: env["R2_ENDPOINT"]), (r"Bucket: $", lambda: env["R2_BUCKET"]),
    (r"Access key ID: $", lambda: env["R2_KEY_ID"]), (r"Secret access key: $", lambda: env["R2_SECRET"]),
    (r'Type "(\w+)" once you have saved it: $', lambda: before_kit()),
]
live = open(log, "a", buffering=1)

def say(text):
    def hide(m):
        with open(os.open(log + ".passwords", os.O_WRONLY | os.O_CREAT | os.O_APPEND, 0o600), "w") as f: f.write(m[1] + "\n")
        return "postgres://[removed]@"
    text = re.sub(r"postgres://app:([^@\s\[]+)@", hide, text)
    for secret in ("R2_KEY_ID", "R2_SECRET"): text = text.replace(env[secret], "[removed]")
    text = text.replace(re.search(r"//([^.]*)", env["R2_ENDPOINT"])[1], "[removed]")
    print(text, flush=True); live.write(text + "\n")

def before_kit():
    here(env["README_BEFORE_KIT"]); return "shop"

def here(command):
    say(f"[on the operator's server] $ {command}")
    p = subprocess.run(["bash", "-c", command], stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    say(p.stdout.rstrip())
    if p.returncode: say(f"FAILED with exit code {p.returncode}"); sys.exit(1)

child, fd = pty.fork()
if child == 0:
    os.environ["TERM"] = "xterm"; os.execvp("ssh", ["ssh", "-tt", *ssh])
PROMPT = re.compile(r"@@(\d+)@@ $")
clean = lambda b: re.sub(r"\r+\n", "\n", re.sub(r"\x1b\[[0-9;?]*[A-Za-z]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[=>]", "", b.decode(errors="replace")))

def until_prompt(limit):
    """Reads and answers until the shell asks for the next command."""
    raw, end, answered = b"", time.time() + limit, 0
    while True:
        if select.select([fd], [], [], 0.4)[0]:
            try: data = os.read(fd, 65536)
            except OSError: data = b""
            if not data: say(clean(raw)); say("FAILED: the connection ended"); sys.exit(1)
            raw += data; continue
        text = clean(raw)
        if (m := PROMPT.search(text)): return text[:m.start()], int(m[1])
        for q, answer in QUESTIONS:
            if re.search(q, text[answered:]):
                answered = len(text); os.write(fd, answer().encode() + b"\r"); break
        if time.time() > end: say(text); say(f"FAILED: no end after {limit} s"); sys.exit(1)

def run(title, command, limit=1800):
    say(f"\n===== {title}\n" + "\n".join("$ " + l for l in command.rstrip().split("\n")) + "\n-----")
    start = time.time()
    # Bracketed paste, as a terminal does it: the whole block is one input.
    os.write(fd, b"\x1b[200~" + command.rstrip().encode() + b"\x1b[201~\r")
    out, code = until_prompt(limit)
    out = out.split("@@RUN@@\n", 1)[-1].replace("@@RUN@@\n", "")
    # A line that a program drew over itself keeps only its last state.
    out = "\n".join(l.rstrip("\r").rsplit("\r", 1)[-1] for l in out.split("\n"))
    failed = re.findall(r"^@@ERR (\d+)@@$", out, re.M)
    say(re.sub(r"^@@ERR (\d+)@@$", r"[a command failed with exit code \1]", out, flags=re.M).rstrip())
    say(f"----- exit code {code}, {time.time() - start:.1f} s")
    if code or failed: say(f"FAILED: {title}"); sys.exit(1)

time.sleep(3)
os.write(fd, b"stty cols 220; trap 'echo @@ERR $?@@' ERR; PS0='@@RUN@@\\n' PS1='@@$?@@ '\r")
until_prompt(60)
for item in items:
    kind, _, what = item.partition(":")
    if kind == "here": here(what)
    elif kind == "line":
        command, branch = re.search(r"^curl .*install\.sh \| bash$", open("README.md").read(), re.M)[0], env.get("README_BRANCH", "main")
        if branch != "main":
            command = command.replace("/main/", f"/{branch}/").replace("| bash", f"| AKUDA_BRANCH={branch} bash")
            say(f"\n(NOT AS IN THE README: it installs the branch {branch}, which is not merged yet)")
        run("README, the one-line install", command)
    elif kind == "readme":
        command = re.findall(r"^akuda restore .*$", open("README.md").read(), re.M)[int(what) - 1].replace("203.0.113.7", env["README_FROM"])
        say(f"\n(the README's example address is replaced by {env['README_FROM']})")
        run(f"README, restore {what}", command)
    elif kind == "type": run("NOT IN THE README", what)
    else:
        n, _, line = what.partition(":")
        command = blocks[n]
        if line: command = [l for l in command.split("\n") if l.strip()][int(line) - 1]
        if env.get("README_AT") and "--at " in command:
            command = re.sub(r'--at "[^"]*"', f'--at "{env["README_AT"]}"', command)
            say(f"\n(the README's example time is replaced by {env['README_AT']})")
        if env.get("README_BRANCH", "main") != "main" and "git clone " in command:
            command = command.replace("git clone ", f"git clone -b {env['README_BRANCH']} ")
            say(f"\n(NOT AS IN THE README: the branch {env['README_BRANCH']} is cloned, which is not merged yet)")
        run(f"README step {n}" + (f", line {line}" if line else ""), command)
os.write(fd, b"\x04"); say("\nREADME STEPS DONE")
