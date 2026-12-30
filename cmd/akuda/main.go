// Command akuda creates and restores databases, and says how well they are
// protected.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"github.com/linoxbt/akuda/internal/create"
	"github.com/linoxbt/akuda/internal/fork"
	"github.com/linoxbt/akuda/internal/pending"
	"github.com/linoxbt/akuda/internal/restore"
	"github.com/linoxbt/akuda/internal/store"
	"github.com/linoxbt/akuda/internal/vx"
)

const usage = `usage:
  akuda create NAME [--disk 20G] [--cpus 1] [--memory 1G] (--from CIDR... | --public) [--kit FILE] [--kit-saved] [--json]
  akuda status NAME [--json]
  akuda backup NAME [--json]
  akuda fork NAME --name FORK (--from CIDR... | --public) [--cert FILE] [--json]
  akuda drill NAME --kit FILE [--at TIME] [--from-copy] [--json]
  akuda restore NAME (--latest | --at TIME) --kit FILE (--from CIDR... | --public) [--replace] [--name MACHINE] [--json]
  akuda restore NAME (--latest | --at TIME) --kit FILE --dry-run [--json]
  akuda restore ... [--from-copy] [--stored-before TIME]
  akuda watch NAME --kit FILE --alert COMMAND [--every 1m] [--drill-every 24h]
  akuda prune NAME --kit FILE --keep 7d [--copy] [--yes] [--json]
  akuda lock-check [--json]
  akuda zero-loss on NAME --receiver ADDRESS [--link FILE] [--wait 30m]
  akuda zero-loss off NAME
  akuda standby NAME --link FILE --kit FILE (--from CIDR... | --public) [--replace]
      [--wake-every 6h] [--sleep-every 4h] [--wake-at 64]
  akuda standby NAME --remove
  akuda takeover NAME [--accept-loss] [--json]
  akuda takeover NAME --auto on|off
  akuda mcp [--kits FOLDER] [--allow-fork] [--allow-restore] [--from CIDR... | --public]

TIME is like 2026-12-30T14:32:07+01:00. --from says who may connect to the
database's port, and can be given several times. --public lets in everyone who gets
through the server's firewall. A restore sets it anew, also on a port that exists.
--replace lets a restore stop the original, if it still runs on this server.
--from-copy reads the backups from the second bucket. --stored-before, with --at, leaves
out what the bucket got after that time, for when somebody else had the bucket's keys.

watch runs until it is stopped, and runs COMMAND in a shell when the database is not
PROTECTED or a drill fails. prune only lists what it would delete, until you give --yes.
zero-loss makes each commit wait until a second server has it too. on and off are run on
the database's server, standby and takeover on the second one. takeover makes that the
database's server, for when the first is lost, and can be run again if it is interrupted.
With --auto on it happens by itself once the first server has not answered for 6 seconds.
lock-check tells whether a bucket lock keeps backups from being deleted.
mcp lets an AI agent look, back up and drill, over MCP on standard input and output. It
finds the kits in FOLDER, as NAME.recovery.json. Forks and restores need their flags.

The bucket and its keys come from R2_ENDPOINT, R2_BUCKET, R2_KEY_ID and
R2_SECRET, and the gateway's URL, as machines reach it, from AKUDA_GATEWAY.
The second bucket, if there is one, comes from R2_COPY_BUCKET,
R2_COPY_KEY_ID, R2_COPY_SECRET and, if it is elsewhere, R2_COPY_ENDPOINT.
AKUDA_PG_DISK is the ID of the Postgres boot disk to copy, and vx finds the
cluster by VIRTAX_API and VIRTAX_API_KEY. AKUDA_PUBLIC_ADDRESS is the server's
address in connection strings and certificates, if callers use another one than virtax
knows.

A connection string names a file NAME.crt, which create, restore and fork write. Clients
need a copy of it to check that they have reached the right database.`

// Exit codes. Those up to 7 follow vx.
const (
	exitFailed      = 1
	exitBadInput    = 2
	exitNotFound    = 3
	exitNotNow      = 4
	exitUnavailable = 7
	exitUnverified  = 10 // restored, and the check found something wrong
	exitNotReached  = 11 // the archive ended before the time that was asked for
)

// machines is replaced in dev builds.
var machines = vx.NewMachines

var databaseName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "lock-check" {
		runLockCheck(context.Background(), os.Args[2:])
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "mcp" {
		runMCP(os.Args[2:])
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "zero-loss" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		runZeroLoss(ctx, os.Args[2:])
		return
	}
	if len(os.Args) < 3 || strings.HasPrefix(os.Args[2], "-") {
		fail(exitBadInput, errors.New(usage))
	}
	name, args := os.Args[2], os.Args[3:]
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	switch os.Args[1] {
	case "create":
		runCreate(ctx, name, args)
	case "status":
		runStatus(ctx, name, args)
	case "backup":
		runBackup(ctx, name, args)
	case "fork":
		runFork(ctx, name, args)
	case "drill":
		runDrill(ctx, name, args)
	case "watch":
		runWatch(ctx, name, args)
	case "prune":
		runPrune(ctx, name, args)
	case "restore":
		runRestore(ctx, name, args)
	case "standby":
		runStandby(ctx, name, args)
	case "takeover":
		runTakeover(ctx, name, args)
	case "receiver": // these two are for the services that standby makes
		runReceiver(name)
	case "keeper":
		runKeeper(ctx, name)
	case "auto": // and this for the one that takeover --auto makes
		runAuto(ctx, name)
	default:
		fail(exitBadInput, errors.New(usage))
	}
}

// parse reads the flags of a command, which takes no other arguments.
func parse(flags *flag.FlagSet, args []string) {
	if flags.Parse(args) != nil || flags.NArg() > 0 {
		fail(exitBadInput, errors.New(usage))
	}
}

// blocks is a flag that can be given several times.
type blocks []string

func (b *blocks) String() string { return strings.Join(*b, " ") }
func (b *blocks) Set(value string) error {
	block, err := netip.ParsePrefix(value)
	if err != nil {
		return errors.New("want a block of addresses, such as 203.0.113.7/32")
	}
	*b = append(*b, block.Masked().String())
	return nil
}

// access is --from and --public. One of them must be given.
type access struct {
	from   blocks
	public bool
}

func (a *access) flags(flags *flag.FlagSet) {
	flags.Var(&a.from, "from", "let in callers from this `CIDR`. Can be given several times")
	flags.BoolVar(&a.public, "public", false, "let in everyone who gets through the server's firewall")
}

func (a *access) check() {
	if (len(a.from) > 0) == a.public {
		fail(exitBadInput, errors.New("say who may connect to the database: --from CIDR, such as --from 203.0.113.7/32, or --public for everyone who gets through the server's firewall"))
	}
}

func log(format string, args ...any) { fmt.Fprintf(os.Stderr, format+"\n", args...) }

func openBucket() *store.Bucket {
	bucket, err := store.NewBucket(strings.TrimSuffix(os.Getenv("R2_ENDPOINT"), "/"), os.Getenv("R2_BUCKET"), os.Getenv("R2_KEY_ID"), os.Getenv("R2_SECRET"))
	if err != nil {
		fail(exitBadInput, err)
	}
	return bucket
}

// openCopy returns the second bucket, or nil if there is none.
func openCopy() *store.Bucket {
	name := os.Getenv("R2_COPY_BUCKET")
	if name == "" {
		return nil
	}
	endpoint := os.Getenv("R2_COPY_ENDPOINT")
	if endpoint == "" {
		endpoint = os.Getenv("R2_ENDPOINT")
	}
	bucket, err := store.NewBucket(strings.TrimSuffix(endpoint, "/"), name, os.Getenv("R2_COPY_KEY_ID"), os.Getenv("R2_COPY_SECRET"))
	if err != nil {
		fail(exitBadInput, fmt.Errorf("the second bucket: %w", err))
	}
	return bucket
}

func openMachines() vx.Machines {
	m, err := machines()
	if err != nil {
		fail(exitFailed, err)
	}
	return m
}

func gatewayURL() string {
	url := os.Getenv("AKUDA_GATEWAY")
	if url == "" {
		fail(exitBadInput, errors.New("AKUDA_GATEWAY is not set"))
	}
	return url
}

// host is where callers reach a public port.
func host(p vx.Port) string {
	if name := os.Getenv("AKUDA_PUBLIC_ADDRESS"); name != "" {
		return name
	}
	return p.Address
}

// writeRoot writes the certificate that clients need. It is no secret, and can be made
// again from the kit, so it may replace an older one.
func writeRoot(file string, root []byte) error {
	if err := os.WriteFile(file, root, 0o644); err != nil {
		return fmt.Errorf("the root certificate for clients: %w", err)
	}
	return nil
}

// address is where callers reach a public port, or "" if there is none.
func address(p vx.Port) string {
	if p.ID == "" {
		return ""
	}
	return net.JoinHostPort(host(p), strconv.Itoa(p.Port))
}

func printJSON(value any) { json.NewEncoder(os.Stdout).Encode(value) }

func exitCode(err error) int {
	var outside *restore.OutsideWindowError
	var gap *restore.GapError
	switch {
	case errors.Is(err, restore.ErrVerify):
		return exitUnverified
	case errors.Is(err, restore.ErrNotReached):
		return exitNotReached
	case errors.As(err, &outside), errors.Is(err, restore.ErrNoCopy):
		return exitBadInput
	case errors.As(err, &gap), errors.Is(err, restore.ErrNoBackup), errors.Is(err, store.ErrConflict),
		errors.Is(err, create.ErrExists), errors.Is(err, create.ErrBusy), errors.Is(err, pending.ErrBusy),
		errors.Is(err, fork.ErrNotRunning), errors.Is(err, restore.ErrOriginalRuns), errors.Is(err, restore.ErrNotArchived):
		return exitNotNow
	case errors.Is(err, store.ErrNotFound):
		return exitNotFound
	case errors.Is(err, store.ErrUnavailable), errors.Is(err, store.ErrUnclear):
		return exitUnavailable
	}
	return exitFailed
}

func fail(code int, err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(code)
}
