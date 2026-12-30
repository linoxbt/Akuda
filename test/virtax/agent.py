#!/usr/bin/env python3
"""The tools for AI agents, used from another computer by a real MCP client.

usage: agent.py SERVER

SERVER is a name for ssh. Akuda was set up there with install.sh. The client is the
official Python SDK (pip install mcp), so it shares no code with `akuda mcp`. It runs
`ssh SERVER akuda mcp`, as the README says. The test makes a database of its own on
SERVER, lets an agent's client use every tool, takes the original away while the client
is connected, and cuts the connection in the middle of the restore. Needs R2_* here, to
compare the bucket before and after. Removes what it made.
"""
import asyncio, json, os, random, re, shlex, signal, subprocess, sys, tempfile, time
from importlib.metadata import version
from mcp import ClientSession, StdioServerParameters
from mcp.client.stdio import stdio_client

SERVER = sys.argv[1]
RUN = f"agent-{random.randrange(10000, 99999)}"
DB, KITS, TMP = f"{RUN}-shop", f"/tmp/{RUN}", tempfile.mkdtemp()
failed, said, secrets = 0, [], {}
LOGIN = r"(postgres:/{2}\w+[:])(?!PASSWORD@)[^@\s\[]+@" # a connection line with its password

def check(title, want, got):
    global failed
    print(f"ok    {title}: {got}" if got == want else f"FAIL  {title}: got {got!r}, want {want!r}", flush=True)
    failed |= got != want

def hide(text):
    for s in secrets.values(): text = text.replace(s, "[removed]")
    return re.sub(LOGIN, r"\1[removed]@", text)

def there(command, stdin=None, may_fail=False):
    p = subprocess.run(["ssh", "-o", "BatchMode=yes", SERVER, f". ~/akuda-env.sh; cd {KITS} 2>/dev/null; {command}"], input=stdin, capture_output=True, text=True)
    if p.returncode and not may_fail: sys.exit(hide(f"FAIL  on {SERVER}: {command}\n{p.stdout}{p.stderr}"))
    return p.stdout.strip()

def vx_list(kind, field): return {x["id"]: x for x in json.loads(there(f"vx {kind} list --json"))[field]}
def on_server(): return {k: set(vx_list(k, f)) for k, f in (("machine", "machines"), ("disk", "disks"), ("network", "networks"), ("port", "ports"), ("secret store", "stores"))}
def machine(name): return next((m for m in vx_list("machine", "machines").values() if m.get("name") == name), None)

def inside(url, m):
    """The connection line for the server itself: a port does not answer the server that it is on."""
    net = next(d for d in m["shape"]["devices"] if d["kind"] == "net")
    return re.sub(r"@[^/]*/(\w+).*", rf"@{net['address']}:5432/\1?sslmode=require", url)

def bucket(method, path):
    e = os.environ
    p = subprocess.run(["curl", "-sS", "--fail", "--retry", "3", "-X", method, "--aws-sigv4", "aws:amz:auto:s3", "-K", "-", f"{e['R2_ENDPOINT']}/{e['R2_BUCKET']}{path}"], input=f'user = "{e["R2_KEY_ID"]}:{e["R2_SECRET"]}"\n', capture_output=True, text=True)
    if p.returncode: sys.exit(hide("FAIL  bucket: " + p.stderr))
    return p.stdout
def objects(): # key: ETag, the first 1000
    return dict(re.findall(r"<Key>([^<]*)</Key>.*?<ETag>([^<]*)</ETag>", bucket("GET", "?list-type=2&prefix=akuda%2F"), re.S))

class Agent:
    """One connection: ssh SERVER akuda mcp FLAGS."""
    def __init__(self, *flags): self.flags = flags
    async def __aenter__(self):
        self.pid = f"{TMP}/pid"
        line = f"akuda mcp --kits {KITS} " + " ".join(self.flags)
        print(f"$ ssh {SERVER} {line}", flush=True)
        self.stdio = stdio_client(StdioServerParameters(command="bash", args=["-c", f'echo $$ >{self.pid}; exec ssh -o BatchMode=yes "$0" "$1"', SERVER, line]), errlog=open(f"{TMP}/err", "a"))
        self.session = ClientSession(*await self.stdio.__aenter__())
        await self.session.__aenter__()
        self.hello = await self.session.initialize()
        said.append(self.hello.model_dump_json())
        return self
    async def __aexit__(self, *e):
        try: await self.session.__aexit__(None, None, None)
        finally: await self.stdio.__aexit__(None, None, None)
    async def tools(self):
        self.list = (await self.session.list_tools()).tools
        said.append(json.dumps([t.model_dump(mode="json") for t in self.list]))
        return sorted(t.name for t in self.list)
    async def call(self, tool, quiet=False, **args):
        async def progress(n, total, message): said.append(message or ""); self.last = message
        start = time.time()
        try:
            r = await self.session.call_tool(tool, args, progress_callback=progress)
            text, bad = r.model_dump_json(), bool(r.model_dump().get("is_error", r.model_dump().get("isError")))
            shown = "\n".join(c.text for c in r.content if hasattr(c, "text"))
        except Exception as e:
            text = shown = f"{type(e).__name__}: {e}"; bad = True
        said.append(text)
        print(f"  {tool}({json.dumps(args)[1:-1]})  ->  {'REFUSED' if bad else 'answer'} after {time.time() - start:.1f} s", flush=True)
        if not quiet: print("\n".join("      " + hide(l)[:260] for l in shown.splitlines()[:14]), flush=True)
        return bad, shown

ALWAYS = ["backup", "drill", "list_databases", "plan_restore", "status"]

async def main():
    print(f"      client: Python SDK for MCP {version('mcp')} on this computer, over ssh to {SERVER}")
    print("--- a person makes the database, with a client that writes to it")
    ip = there("ip route get 1.1.1.1 | grep -oP 'src \\K\\S+'")
    there(f"mkdir -m 700 {KITS}")
    made = json.loads(there(f"cd {KITS}; akuda create {DB} --from {ip}/32 --kit {DB}.recovery.json --kit-saved --json 2>create.err || {{ cat create.err; false; }}"))
    kit = there(f"cat {DB}.recovery.json"); url = made["url"]
    def words(x):
        for v in (x.values() if isinstance(x, dict) else x if isinstance(x, list) else ()): yield from words(v)
        if isinstance(x, str): yield from re.findall(r"[A-Za-z0-9+/=_-]{16,}", x)
    # Everything long in the kit that is not an ID or a certificate is a secret.
    print("      the kit's fields: " + ", ".join(json.loads(kit)))
    for k, v in json.loads(kit).items():
        if re.search("key|secret|password|identity", k, re.I):
            for i, w in enumerate(words([v] if isinstance(v, str) else v)): secrets[f"the kit's {k} {i}"] = w
    secrets["the database's password"] = re.search(r"//\w+:([^@]+)@", url)[1]
    for n in ("R2_KEY_ID", "R2_SECRET"): secrets[n] = os.environ[n]
    secrets["the virtax API key"] = there("printf %s $VIRTAX_API_KEY")
    print("      secrets to look for in every answer: " + ", ".join(secrets))
    assert len(secrets) >= 5
    first = machine(DB); there("umask 077; cat >url", inside(url, json.loads(there(f"vx machine get {first['id']} --json"))))
    there(f"touch rows.log; DATABASE_URL=$(cat url) setsid nohup ~/akuda/bin/writer write --log rows.log >writer.out 2>&1 </dev/null & echo $! >writer.pid")
    before, stored = on_server(), objects()
    print(f"      machine {first['id']}, {len(stored)} objects in the bucket")

    print("--- no flags: what every agent gets")
    async with Agent() as a:
        check("tools", ALWAYS, await a.tools())
        for t in a.list: print(f"      {t.name}: takes {', '.join(t.input_schema.get('properties', {})) or 'nothing'}")
        for tool in ("fork", "restore", "delete", "delete_database", "prune", "stop", "create"):
            bad, _ = await a.call(tool, quiet=True, database=DB, name=f"{RUN}-x"); check(f"{tool} is refused", True, bad)
        bad, text = await a.call("list_databases"); check("it lists the database", True, not bad and DB in text)
        bad, text = await a.call("status", database=DB); check("status says PROTECTED", True, not bad and "PROTECTED" in text and "UNPROTECTED" not in text)
        bad, text = await a.call("plan_restore", database=DB); check("plan_restore answers", True, not bad)
        bad, _ = await a.call("plan_restore", database=DB, at="2020-01-01T00:00:00Z"); check("a time before the first backup is refused", True, bad)
        bad, _ = await a.call("backup", database=DB); check("backup works", True, not bad)
        print("  a drill, and a backup while it runs")
        drill = asyncio.create_task(a.call("drill", database=DB)); await asyncio.sleep(4)
        bad, text = await a.call("backup", database=DB); check("the second change waits its turn: refused", True, bad and "still running" in text)
        bad, _ = await a.call("status", quiet=True, database=DB); check("status still answers", True, not bad)
        bad, text = await drill; check("drill works", True, not bad)
        for name in ("--help", "../" + DB, f"{DB}; id", f"{DB} --replace", ""):
            bad, text = await a.call("status", quiet=True, database=name); check(f"the name {name!r} is refused", True, bad)
        bad, text = await a.call("drill", quiet=True, database=DB, at="--kit=/etc/passwd"); check("a time that is an option is refused", True, bad)
        await asyncio.sleep(12); _, text = await a.call("plan_restore", quiet=True, database=DB); at = json.loads(text)["window_to"]
        bad, text = await a.call("plan_restore", database=DB, at=at); check("plan_restore for a chosen time answers", True, not bad)
        bad, text = await a.call("drill", database=DB, at=at); check("and a drill to that time works", True, not bad)
    p = subprocess.run(["ssh", SERVER, f"akuda mcp --from {ip}/32"], stdin=subprocess.DEVNULL, capture_output=True, text=True)
    print("      " + p.stderr.strip()); check("--from without a tool that needs it: exit code", 2, p.returncode)

    print("--- only --allow-fork")
    async with Agent("--allow-fork", f"--from {ip}/32") as a:
        check("tools", sorted(ALWAYS + ["fork"]), await a.tools())
        bad, _ = await a.call("restore", quiet=True, database=DB); check("restore is refused", True, bad)
        bad, text = await a.call("fork", database=DB, name=f"{RUN}-try"); check("fork works", True, not bad)
        secrets["the fork's password"] = re.search(r"//\w+:([^@]+)@", there(f"cat {RUN}-try.url"))[1]
        check("the connection line is in a private file on the server", "600", there(f"stat -c %a {RUN}-try.url"))
        fork = json.loads(text)["machine"]
        n = there(f"""PW=$(sed 's|.*//app:||; s|@.*||' {RUN}-try.url); vx machine exec {fork} -- bash -c 'PGPASSWORD=$1 psql -h "$(hostname -I | cut -d" " -f1)" -U app -d app -XAtqc "select count(*) from akuda_writer" 2>&1' _ "$PW" """, may_fail=True)
        print(f"      a client signs in to the fork with that password, and counts the rows of the original: {hide(n)}"); check("the password works", True, n.isdigit() and int(n) > 0)
        bad, _ = await a.call("fork", database=DB, name=f"{RUN}-try"); check("the same name again is refused", True, bad)
        bad, _ = await a.call("fork", quiet=True, database=DB, name=f"{RUN}-pub", public=True); check("a fork that asks for --public is refused", True, bad)

    print("--- only --allow-restore, while the database runs")
    async with Agent("--allow-restore", f"--from {ip}/32") as a:
        check("tools", sorted(ALWAYS + ["restore"]), await a.tools())
        t = next(t for t in a.list if t.name == "restore"); check("restore takes no way to replace", ["at", "database"], sorted(t.input_schema["properties"]))
        bad, text = await a.call("restore", database=DB); check("it is refused", True, bad and "still runs" in text)
        for extra in ({"replace": True}, {"at": f"{at} --replace"}, {"at": "--replace"}):
            bad, _ = await a.call("restore", quiet=True, database=DB, **extra); check(f"and with {extra}", True, bad)
        m = machine(DB); check("the original still runs, the same machine", (first["id"], "running"), (m["id"], m["phase"]))
        n = int(there("wc -l <rows.log")); time.sleep(2); check("and its client still writes", True, int(there("wc -l <rows.log")) > n)

    print("--- after all that: what was there before the agent came")
    now, kept = on_server(), objects()
    for kind in before: check(f"{kind}s that are gone", [], sorted(before[kind] - now[kind]))
    check("objects in the bucket that are gone or changed", [], sorted(k for k in stored if k in kept and kept[k] != stored[k] and "/databases/" not in k) + sorted(set(stored) - set(kept)))
    print(f"      new: {', '.join(f'{len(now[k] - before[k])} {k}s' for k in before)}, {len(set(kept) - set(stored))} objects. The fork is one of them")

    print("--- the original is lost, and the agent's connection is cut during the restore")
    there("sleep 12; kill $(cat writer.pid)"); there(f"vx machine stop {first['id']} --force --wait; for i in $(seq 40); do vx machine remove {first['id']} --disks all && break; sleep .5; done")
    check("the machine is gone", None, machine(DB))
    async def cut():
        async with Agent("--allow-fork", "--allow-restore", f"--from {ip}/32") as a:
            check("tools, with both flags", sorted(ALWAYS + ["fork", "restore"]), await a.tools())
            a.last = ""
            task = asyncio.create_task(a.call("restore", database=DB))
            await asyncio.sleep(6)
            print(f"      the restore's last message: {hide(a.last)}\n      kill -9 of the client's ssh"); check("the restore was still running then", True, not task.done())
            os.kill(int(open(a.pid).read()), signal.SIGKILL)
            await asyncio.wait_for(task, 20)
    start = time.time()
    try: await cut()
    except BaseException as e: print(f"      the client's connection ended: {type(e).__name__}")
    check("akuda mcp and the restore go on without a client", True, int(there(f"pgrep -cf 'akuda (mcp --kits {KITS}|restore {DB})'", may_fail=True) or 0) > 0)
    while time.time() - start < 180 and int(there(f"pgrep -cf 'akuda (mcp --kits {KITS}|restore {DB})'", may_fail=True) or 0): time.sleep(2)
    print(f"      they ended {time.time() - start:.0f} s after the start")
    check("processes left", "0", there(f"pgrep -cf 'akuda (mcp --kits {KITS}|restore {DB})'", may_fail=True))
    there("umask 077; cat >url", inside(url, json.loads(there(f"vx machine get {json.loads(there(f'akuda status {DB} --json'))['machine']} --json"))))
    out = there(f"akuda status {DB}; echo; DATABASE_URL=$(cat url) ~/akuda/bin/writer verify --log rows.log 2>&1; echo verify $?", may_fail=True); print("\n".join("      " + hide(l) for l in out.splitlines()))
    check("the database is back, and PROTECTED", True, f"{DB}: PROTECTED" in out); check("verify", True, "verify 0" in out); check("holes", "0", (re.search(r"holes\s+(\d+)", out) or [0, None])[1])
    async with Agent() as a:
        bad, text = await a.call("status", database=DB); check("a new agent sees it too", True, not bad and "PROTECTED" in text)

    print("--- every answer, description and progress message that the clients got")
    everything = "\n".join(said); print(f"      {len(said)} messages, {len(everything)} characters")
    for name, value in secrets.items(): check(f"they are free of {name}", True, value not in everything)
    check("and of a connection line with a password", True, not re.search(LOGIN, everything))

def clean_up():
    print("--- what the test made is removed")
    script = f"""vx machine list --json | jq -r '.machines[] | select((.name // "") | startswith("{RUN}")) | .id' | while read -r m; do vx machine stop $m --force --wait >/dev/null 2>&1; for i in $(seq 40); do vx machine remove $m --disks all >/dev/null 2>&1 && break; sleep .5; done; echo $m >>gone; done
      kill $(cat writer.pid) 2>/dev/null
      vx port list --json | jq -r '.ports[] | select((.name // "") | startswith("{RUN}")) | .id' | while read -r x; do vx port release $x >/dev/null; done
      for k in 'point:points' 'disk:disks' 'network:networks' 'secret store:stores'; do vx ${{k%:*}} list --json | jq -r ".${{k#*:}}[]? | select((.name // \\"\\") | startswith(\\"{RUN}\\")) | .id" | while read -r x; do for i in $(seq 20); do vx ${{k%:*}} remove $x >/dev/null 2>&1 && break; sleep .5; done; done; done; cat gone"""
    gone = there(script, may_fail=True).split()
    db = json.loads(there(f"cat {DB}.recovery.json"))["id"]
    mine = [k for k in objects() if db in k]
    for key in objects():
        if key.endswith("/meta.json") and f'"{db}"' in (meta := bucket("GET", "/" + key)):
            mine += [k for k in objects() if k.startswith(key[:-9])]
            gone.append(json.loads(meta)["owner_machine"])
    mine += [k for k in objects() if any(k.endswith(f"/machines/{m}.json") for m in gone)]
    for k in sorted(set(mine)): bucket("DELETE", "/" + k)
    there(f"rm -rf {KITS}")
    left = [x["id"] for k, f in (("machine", "machines"), ("disk", "disks"), ("network", "networks"), ("port", "ports"), ("secret store", "stores")) for x in vx_list(k, f).values() if (x.get("name") or "").startswith(RUN)]
    check("left on the server", [], left); print(f"      {len(set(mine))} objects removed from the bucket")

try: asyncio.run(main())
finally:
    try: clean_up()
    except (Exception, SystemExit) as e: print(f"FAIL  cleaning up: {hide(str(e))}"); failed = 1
print("AGENT TOOLS " + ("FAILED" if failed else "PASS")); sys.exit(failed)
