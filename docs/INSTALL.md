# Set up a server by hand

[install.sh](../install.sh) does steps 1 to 4 for you, on a server without virtax:

```bash
curl -fsSL https://raw.githubusercontent.com/linoxbt/Akuda/main/install.sh | bash
```

It asks for the bucket and its key, checks them before it changes anything, and took [173 s](../evidence/phase-10/install.txt) and [245 s](../evidence/phase-10/f8-part-2.txt#L306) on two new servers. If it is stopped, run the same line again and [it goes on](../evidence/phase-10/install-stopped.txt). When all is done, it says so and changes nothing.

The steps below do the same by hand. They [were pasted](../evidence/phase-10/install-by-hand.txt) into a terminal on a new server made from the stock Ubuntu image, and steps 1 to 4 took 208 s there.

## Quick start

This installs virtax 0.1.27, the version that every test was last run with. It promises no more memory than the server has: with 16 GB, databases and forks of 1 GiB each together can have [about 15 GiB](../evidence/phase-10/memory.txt). Akuda says so when there is no room, and makes nothing.

You need a server with Ubuntu 26.04, `/dev/kvm`, 4 CPUs, 16 GB of memory and a 100 GB disk, a user with passwordless `sudo`, and an R2 bucket with a key limited to it. On Google Cloud, use an `n2-standard-4` with nested virtualization. No firewall port has to be open. Run everything on the server, in one shell.

**1. Tools and this repo**

```bash
sudo apt-get update && sudo apt-get install -y git make jq curl
mkdir -p ~/.local && curl -fsSL https://go.dev/dl/go1.27.5.linux-amd64.tar.gz | tar xz -C ~/.local
export PATH=$HOME/.local/bin:$HOME/.local/go/bin:$PATH
git clone https://github.com/linoxbt/Akuda.git ~/akuda && cd ~/akuda && make build
```

**2. virtax**

```bash
# All of our Google Cloud servers have this setting. We have not tested without it.
echo 'net.ipv4.conf.all.rp_filter = 2' | sudo tee /etc/sysctl.d/61-rp-filter.conf && sudo sysctl -q --system

# The installer works over SSH, also from the server to itself.
ssh-keygen -q -t ed25519 -N '' -f ~/.ssh/virtax_self && cat ~/.ssh/virtax_self.pub >>~/.ssh/authorized_keys
IP=$(ip route get 1.1.1.1 | grep -oP 'src \K\S+') CARD=$(ip route get 1.1.1.1 | grep -oP 'dev \K\S+')
printf 'Host akuda-self\n  HostName %s\n  IdentityFile ~/.ssh/virtax_self\n  StrictHostKeyChecking accept-new\n' $IP >>~/.ssh/config

mkdir -p ~/virtax && chmod 700 ~/virtax && cd ~/virtax
curl -fsSL https://storage.googleapis.com/virtax-releases/install-virtax-install.sh | VIRTAX_VERSION=0.1.27 sh
curl -fsSL https://storage.googleapis.com/virtax-releases/install-vx.sh | VIRTAX_VERSION=0.1.27 sh
sed "s/SERVER_IP/$IP/; s/SERVER_CARD/$CARD/; s/SSH_TARGET/$USER@akuda-self/" ~/akuda/deploy/one-server.toml >cluster.toml
./virtax-install up cluster.toml
```

Keep `~/virtax/.virtax-state` private and safe. Every later change needs it.

**3. The bucket's keys, and the settings for `akuda`**

```bash
read -rp 'R2 endpoint, https://ACCOUNT_ID.r2.cloudflarestorage.com: ' R2_ENDPOINT; read -rp 'Bucket: ' R2_BUCKET
read -rsp 'Access key ID: ' R2_KEY_ID; echo; read -rsp 'Secret access key: ' R2_SECRET; echo
(umask 077; mkdir -p ~/.config/akuda
 printf 'R2_%s=%q\n' ENDPOINT "$R2_ENDPOINT" BUCKET "$R2_BUCKET" KEY_ID "$R2_KEY_ID" SECRET "$R2_SECRET" >~/.config/akuda/r2.env)

cat >~/akuda-env.sh <<END
export PATH=\$HOME/.local/bin:\$HOME/.local/go/bin:\$PATH
export VIRTAX_API=$IP VIRTAX_API_KEY=\$(cat ~/virtax/.virtax-state/api-key)
set -a; . ~/.config/akuda/r2.env; set +a
export AKUDA_GATEWAY=http://10.64.255.200:9000 AKUDA_PG_DISK=\$(cat ~/virtax/disk 2>/dev/null)
END
. ~/akuda-env.sh
```

**4. The gateway, the guest service and the Postgres disk**

```bash
STORE=$(vx secret store create --name akuda-r2 --json | jq -r .id)
printf %s "$R2_KEY_ID" | vx secret set $STORE/r2-key-id; printf %s "$R2_SECRET" | vx secret set $STORE/r2-secret
sudo install -D -m 755 ~/akuda/bin/akuda-gateway /opt/akuda/akuda-gateway
sed "s/sto_\.\.\./$STORE/g; s/\"BUCKET\"/\"$R2_BUCKET\"/; s|https://ACCOUNT_ID.r2.cloudflarestorage.com|$R2_ENDPOINT|" \
  ~/akuda/deploy/cluster.toml.example >>cluster.toml
./virtax-install up cluster.toml
cd ~/akuda && deploy/postgres-disk.sh >~/virtax/disk && . ~/akuda-env.sh
```

**5. A database**

```bash
bin/akuda create shop --disk 5G --from $IP/32 --kit shop.recovery.json
bin/akuda status shop
bin/akuda fork shop --name shop-test --from $IP/32
bin/akuda drill shop --kit shop.recovery.json
```

`--from` says who may connect to the database's port, and can be given several times. `$IP` is this server's own address, which is only good for a first try: a port never answers the server that it is on. Give the address of the computer that your program runs on. Akuda does not guess: it wants `--from`, or `--public` for everyone who gets through the server's firewall, and prints who may connect.

The connection is for the role `app`, which owns the database `app` and has no other right. The superuser stays inside the machine, for Akuda itself.

Connections from the network must use TLS. The connection line ends in `sslmode=verify-full&sslrootcert=shop.crt`, so that a client also checks that it reached this database. **Give clients a copy of `shop.crt`**, in the folder they run in, or with its path in the line. It is no secret, and stays the same after a restore. A fork has [one of its own](../evidence/phase-7/tls.txt).

**Copy `shop.recovery.json` off the server.** It holds the encryption key, and without
it the backups cannot be read.

**6. When the server is gone**, do steps 1 to 4 on another one, copy the kit there, and:

```bash
bin/akuda restore shop --latest --from $IP/32 --kit shop.recovery.json
bin/akuda restore shop --at "2026-12-30T14:32:07+01:00" --from $IP/32 --replace --kit shop.recovery.json   # or a chosen time
```

The second command has `--replace` because after the first one `shop` runs on this server. Akuda refuses to restore beside a running original, because its clients would go on writing to a copy that is no longer the database. With `--replace` it shuts the original down first and keeps its disks. For `--latest` it also checks that every write of the original is in the bucket before it goes on. If the restore then fails, it starts the original again.

**Akuda sees only the server it runs on.** If the original still runs on another one, Akuda cannot know. Stop it there yourself.

**7. Before it holds data that matters**

- **Lock the backups.** In Cloudflare, open the bucket's settings, add a bucket lock rule for the prefix `akuda/v1/lineages/`, and keep objects for 8 days or more. Then `bin/akuda lock-check` must say `locked`. Use no prefix above it: Akuda has to change the records next to it.
- **Keep a second copy.** Make another bucket with a key of its own, and use the two lines for it in [deploy/cluster.toml.example](../deploy/cluster.toml.example). `akuda status` says whether the copy is complete.
- **Get alerts.** [deploy/akuda-watch.service](../deploy/akuda-watch.service) runs `akuda watch`. Run it on another server than the database's: a dead server alerts nobody.

## The zero-loss mode

An option, and off unless you switch it on. A second server then confirms every commit before your client hears of it, so a write that was confirmed is not lost with the first server. The price: writes are slower, and they **stop while the second server is away**. Read [its limits](LIMITS.md#the-zero-loss-mode) first.

You need a second server, set up with steps 1 to 4 and the same bucket, and a private network between the two. Nothing has to be reachable from the internet. `A` and `B` are their private addresses.

**On the second server**, once:

```bash
sudo apt-get install -y postgresql-client-18      # for pg_receivewal
```

**On the first server**, where `shop` runs. The command waits until the second server is ready, so leave it running:

```bash
bin/akuda zero-loss on shop --receiver $B --link shop.link.json
```

Copy `shop.link.json` and the recovery kit to the second server. The link file holds a password: delete it when you are done. **Then on the second server:**

```bash
bin/akuda standby shop --link shop.link.json --kit shop.recovery.json --from 203.0.113.7/32
```

It prints **one connection line with both servers in it**. Give clients that line: they use whichever server accepts writes, and `shop.crt` stays the same.

**When the first server is gone**, on the second one:

```bash
bin/akuda takeover shop
```

**Or let it take over by itself:**

```bash
bin/akuda takeover shop --auto on      # and --auto off before you restart the first server
```

It acts once the first server has answered nothing for 6 seconds, no ping and no connection. A restart of Postgres does not set it off, but a restart of the whole server does.

`akuda status shop` says on both servers how the mode is, and `akuda watch` raises an alert when it is not well. After a takeover the mode is off. Set up another second server, and switch it on again.

[.env.example](../.env.example) lists every setting that `akuda` reads.
