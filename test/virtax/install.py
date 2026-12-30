#!/usr/bin/env python3
"""The one-line install on a clean server, in a real terminal, as a person does it.

usage: install.py SERVER clean    a wrong key, the whole install, the line once more, and
                                  then the first commands of the README
       install.py SERVER stops    the install is stopped five times, in every part and in two
                                  ways, and the same line is run again each time

SERVER is a name for ssh, with the stock image on it. AKUDA_BRANCH is the branch to
install, main if it is not set. The answers come from R2_ENDPOINT, R2_BUCKET, R2_KEY_ID
and R2_SECRET. They are typed into the terminal and shown here as [removed].
"""
import os, pty, re, select, signal, subprocess, sys, time

server, what = sys.argv[1:]
env = os.environ
BRANCH = env.get("AKUDA_BRANCH", "main")
LINE = f"curl -fsSL https://raw.githubusercontent.com/linoxbt/Akuda/{BRANCH}/install.sh | " + ("bash" if BRANCH == "main" else f"AKUDA_BRANCH={BRANCH} bash")
WRONG = env["R2_SECRET"][::-1]
HIDDEN = [env["R2_SECRET"], WRONG, env["R2_KEY_ID"], re.search(r"//([^.]*)", env["R2_ENDPOINT"])[1]]
failed = 0

def check(title, want, got):
    global failed
    ok = got == want
    print(f"ok    {title}: {got}" if ok else f"FAIL  {title}: got {got!r}, want {want!r}", flush=True)
    failed |= not ok

def say(text):
    text = re.sub(r"postgres://app:[^@\s\[]+@", "postgres://app:[removed]@", text)
    for s in HIDDEN: text = text.replace(s, "[removed]")
    print(text, flush=True)

def clean(b):
    text = re.sub(r"\x1b\[[0-9;?]*[A-Za-z]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[=>]", "", b.decode(errors="replace"))
    text = re.sub(r"\r+\n", "\n", text)
    # A line that a program drew over itself keeps only its last state.
    return "\n".join(l.rstrip("\r").rsplit("\r", 1)[-1] for l in text.split("\n"))

def there(command):
    return subprocess.run(["ssh", "-n", "-o", "BatchMode=yes", server, command], capture_output=True, text=True).stdout.strip()

class Terminal:
    """A shell on the server, through ssh, with a terminal."""
    PROMPT = re.compile(r"@@(\d+)@@ $")
    def __init__(self):
        self.child, self.fd = pty.fork()
        if self.child == 0:
            os.environ["TERM"] = "xterm"; os.execvp("ssh", ["ssh", "-tt", server])
        time.sleep(3)
        os.write(self.fd, b"stty cols 200; PS0='@@RUN@@\\n' PS1='@@$?@@ '\r")
        self.read(60, {})
    def read(self, limit, answers, stop=None):
        """Answers questions until the shell is back. stop is (pattern, seconds, how)."""
        raw, end, answered, due = b"", time.time() + limit, 0, None
        while True:
            if select.select([self.fd], [], [], 0.3)[0]:
                try: data = os.read(self.fd, 65536)
                except OSError: data = b""
                if not data: return clean(raw), None, raw
                raw += data
            text = clean(raw)
            if (m := self.PROMPT.search(text)) and len(text) > 0: return text[:m.start()], int(m[1]), raw
            for question, answer in answers.items():
                if (m := re.search(question, text[answered:])):
                    answered += m.end(); os.write(self.fd, answer.encode() + b"\r")
            if stop and due is None and re.search(stop[0], text): due = time.time() + stop[1]
            if due and time.time() > due:
                due, how, stop = None, stop[2], None
                if how == "ctrl-c": os.write(self.fd, b"\x03")
                else: os.kill(self.child, signal.SIGKILL); os.waitpid(self.child, 0); return text, None, raw
            if time.time() > end: say(text); print(f"FAIL  no end after {limit} s"); sys.exit(1)
    def run(self, command, answers={}, stop=None, limit=1800):
        say(f"\n{server} $ {command}")
        start = time.time()
        os.write(self.fd, command.encode() + b"\r")
        text, code, raw = self.read(limit, answers, stop)
        text = text.split("@@RUN@@\n", 1)[-1]
        say(text.rstrip())
        took = time.time() - start
        say(f"----- " + (f"exit code {code}" if code is not None else "the connection was cut") + f", {took:.1f} s")
        for s in (env["R2_KEY_ID"], env["R2_SECRET"], WRONG):
            if s in raw.decode(errors="replace"): check("a key was shown on the terminal", False, True)
        return text, code, took

def answers(secret):
    return {r"R2 endpoint, [^\n]*: $": env["R2_ENDPOINT"], r"Bucket: $": env["R2_BUCKET"], r"Access key ID: $": env["R2_KEY_ID"], r"Secret access key: $": secret}

def describe(title):
    print(f"--- {title}")
    say(there(""". /etc/os-release; echo "$PRETTY_NAME, kernel $(uname -r), $(nproc) CPUs, $(free -g | awk '/Mem/ {print $2}') GiB, disk $(df -h / | awk 'END {print $2}'), up since $(uptime -s) UTC"
      echo "home: $(ls -A ~ | xargs)"; ls -d /opt/akuda /var/lib/virtax /etc/virtax 2>&1"""))

def result():
    print("--- what is there now")
    say(there(""". ~/akuda-env.sh; echo "virtax $(vx version)"; vx node list; vx host-service list 2>/dev/null; vx disk list; vx secret store list; git -C ~/akuda log -1 --format='Akuda %H'"""))
    check("the private files are for this user only", "600 600 700", there("stat -c %a ~/.config/akuda/r2.env ~/virtax/.virtax-state/api-key ~/virtax | xargs"))
    check("the gateway answers", "yes", there("curl -s -m 5 -o /dev/null http://10.64.255.200:9000/ && echo yes || echo no"))
    check("the server takes machines", "serving", there(". ~/akuda-env.sh; vx node list --json | jq -r '.members[] | select(.name == \"worker-0\").membership'"))
    check("Postgres disks, secret stores, leftover machines and networks", "1 1 0 0", there(""". ~/akuda-env.sh; echo $(vx disk list --json | jq '.disks | length') $(vx "secret" store list --json | jq '.stores | length') $(vx machine list --json | jq '.machines | length') $(vx network list --json | jq '.networks | length')"""))

if what == "clean":
    describe("the server before"); check("it is clean: Akuda or virtax files", "0", there("ls -d ~/akuda ~/virtax ~/.config/akuda /opt/akuda /var/lib/virtax /etc/virtax 2>/dev/null | wc -l"))
    t = Terminal()
    print("\n--- a wrong secret key")
    text, code, _ = t.run(LINE, answers(WRONG))
    check("it stops", True, code not in (0, None)); check("it says why", True, "the bucket refuses this key (HTTP 403)" in text)
    check("files of Akuda or virtax, and settings kept", "0", there("ls -d ~/akuda ~/virtax ~/.config/akuda /opt/akuda /var/lib/virtax /etc/virtax 2>/dev/null | wc -l"))
    print("\n--- the right one")
    text, code, took = t.run(LINE, answers(env["R2_SECRET"]))
    check("exit code", 0, code); check("it says that Akuda is ready", True, "Akuda is ready." in text)
    if code: sys.exit(1)
    print(f"RESULT one-line install, from the line to a ready server: {took:.0f} s")
    result()
    print("\n--- the same line when all is done")
    text, code, took = t.run(LINE)
    check("exit code", 0, code); check("it changes nothing and says so", True, "Akuda is set up here already" in text and took < 20)
    print("\n--- the first commands, in the same terminal")
    ip = there("ip route get 1.1.1.1 | grep -oP 'src \\K\\S+'")
    ask = {r'Type "\w+" once you have saved it: $': "shop"}
    for command, want in ((f"akuda create shop --from {ip}/32", "shop"), ("akuda status shop", "shop: PROTECTED"), (f"akuda fork shop --name shop-test --from {ip}/32", "shop-test"), ("akuda drill shop --kit shop.recovery.json", "the drill of shop passed"), ("akuda status shop", "shop: PROTECTED")):
        text, code, _ = t.run(command, ask)
        check("exit code", 0, code); check(f"it says {want!r}", True, want in text)
else:
    describe("the server before")
    t, first = Terminal(), True
    for title, stop in (("Ctrl-C in part 1, 20 s in", (r"1 of 4", 20, "ctrl-c")), ("Ctrl-C in part 2, 15 s in", (r"2 of 4", 15, "ctrl-c")), ("the connection is cut in part 2, 40 s in", (r"2 of 4", 40, "cut")), ("Ctrl-C in part 3, 6 s in", (r"3 of 4", 6, "ctrl-c")), ("the connection is cut in part 4, 12 s in", (r"4 of 4", 12, "cut"))):
        print(f"\n--- {title}")
        text, code, _ = t.run(LINE, answers(env["R2_SECRET"]) if first else {}, stop)
        check("it was stopped", True, code != 0 and "Akuda is ready." not in text); first = False
        if code is None: time.sleep(5); t = Terminal()
    print("\n--- the same line, to the end")
    text, code, took = t.run(LINE)
    check("exit code", 0, code); check("it says that Akuda is ready", True, "Akuda is ready." in text)
    result()
print("INSTALL " + ("FAILED" if failed else "PASS")); sys.exit(failed)
