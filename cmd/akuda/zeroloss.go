package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/netip"
	"os"
	"syscall"
	"time"

	"github.com/linoxbt/akuda/internal/client"
	"github.com/linoxbt/akuda/internal/standby"
	"github.com/linoxbt/akuda/internal/store"
	"github.com/linoxbt/akuda/internal/vx"
)

func standbyRunner() standby.Runner {
	return standby.Runner{Bucket: openBucket(), Machines: openMachines(), Log: log, Host: host}
}

// runZeroLoss is akuda zero-loss on|off NAME, on the primary's server.
func runZeroLoss(ctx context.Context, args []string) {
	if len(args) < 2 || (args[0] != "on" && args[0] != "off") || !databaseName.MatchString(args[1]) {
		fail(exitBadInput, errors.New(usage))
	}
	on, name := args[0] == "on", args[1]
	flags := flag.NewFlagSet("zero-loss", flag.ContinueOnError)
	receiver, link, wait := "", "", 30*time.Minute
	if on {
		flags.StringVar(&receiver, "receiver", "", "private `address` of the second server")
		flags.StringVar(&link, "link", name+".link.json", "`file` for the second server")
		flags.DurationVar(&wait, "wait", wait, "how long to wait for the second server")
	}
	parse(flags, args[2:])
	r := standbyRunner()
	if !on {
		if err := r.Off(ctx, name); err != nil {
			fail(exitCode(err), err)
		}
		fmt.Printf("the zero-loss mode of %s is off. Commits do not wait any more, and those that did have gone on\n", name)
		return
	}
	address, err := netip.ParseAddr(receiver)
	if err != nil {
		fail(exitBadInput, errors.New("--receiver needs the second server's address, such as 10.132.0.4"))
	}
	if !address.IsPrivate() {
		fail(exitBadInput, fmt.Errorf("%s is not a private address, and the WAL must not go through the internet", address))
	}
	if err := r.On(ctx, name, address, link, wait); err != nil {
		fail(exitCode(err), err)
	}
	fmt.Printf("the zero-loss mode of %s is on. From now on a commit is confirmed only once %s has it too\n", name, address)
}

// runStandby is akuda standby NAME, on the second server.
func runStandby(ctx context.Context, name string, args []string) {
	flags := flag.NewFlagSet("standby", flag.ContinueOnError)
	link := flags.String("link", "", "the `file` that akuda zero-loss on has written")
	kit := flags.String("kit", "", "recovery kit `file`")
	remove := flags.Bool("remove", false, "remove the standby")
	replace := flags.Bool("replace", false, "stop an old copy of the database on this server first")
	wakeEvery := flags.Duration("wake-every", standby.WakeEvery, "wake the standby at least this often")
	sleepEvery := flags.Duration("sleep-every", standby.SleepEvery, "let it sleep at most this often")
	wakeAt := flags.Int("wake-at", standby.WakeAt, "wake it once this many WAL `segments` wait")
	var who access
	who.flags(flags)
	parse(flags, args)
	if !databaseName.MatchString(name) {
		fail(exitBadInput, errors.New(usage))
	}
	if *remove {
		if err := standbyRunner().Remove(ctx, name); err != nil {
			fail(exitCode(err), err)
		}
		fmt.Printf("the standby of %s is removed from this server\n", name)
		return
	}
	who.check()
	if *link == "" || *kit == "" || *wakeEvery < time.Second || *sleepEvery < 0 || *wakeAt < 1 {
		fail(exitBadInput, errors.New(usage))
	}
	options, err := readOptions(name, *kit, "", "")
	if err != nil {
		fail(exitBadInput, err)
	}
	o := standby.Options{Key: options.Key, Authority: options.Authority, Replace: *replace}
	if o.Kit, err = os.ReadFile(*kit); err != nil {
		fail(exitBadInput, err)
	}
	raw, err := os.ReadFile(*link)
	if err != nil {
		fail(exitBadInput, err)
	}
	if json.Unmarshal(raw, &o.Setup.Link) != nil || o.Setup.Link.Database != options.DB || o.Setup.Link.Name != name {
		fail(exitBadInput, fmt.Errorf("%s is not the link of %s", *link, name))
	}
	o.Setup.From, o.Setup.WakeEvery, o.Setup.SleepEvery, o.Setup.WakeAt = who.from, *wakeEvery, *sleepEvery, *wakeAt
	r := standbyRunner()
	r.Gateway = gatewayURL()
	s, port, err := r.Make(ctx, o)
	if err != nil {
		fail(exitCode(err), fmt.Errorf("%w\nRun the same command again to go on", err))
	}
	fmt.Printf("the standby of %s is ready: machine %s\nakuda takeover %s makes this server the primary, once the other one is lost\n", name, s.Machine, name)
	if address(port) != "" {
		fmt.Printf("callers:     %s\nconnection:  %s\nThis line names both servers, and a client goes to the one that takes writes. The password is the one it had.\n",
			vx.Port{From: who.from}.Callers(), client.URLs([]string{s.Link.Clients, address(port)}, "", name+".crt"))
	}
}

func runTakeover(ctx context.Context, name string, args []string) {
	flags := flag.NewFlagSet("takeover", flag.ContinueOnError)
	asJSON := flags.Bool("json", false, "print the result as JSON")
	acceptLoss := flags.Bool("accept-loss", false, "take over even if commits did not wait for this server")
	auto := flags.String("auto", "", "`on or off`: take over without being asked, once the first server is gone")
	parse(flags, args)
	if *auto != "" {
		if (*auto != "on" && *auto != "off") || *asJSON || *acceptLoss {
			fail(exitBadInput, errors.New(usage))
		}
		if err := standbyRunner().SetAuto(ctx, name, *auto == "on"); err != nil {
			fail(exitCode(err), err)
		}
		if *auto == "off" {
			fmt.Printf("this server takes %s over only when you say so: akuda takeover %s\n", name, name)
			return
		}
		fmt.Printf("this server takes %s over by itself once the first server has not answered for 6 s. Before you restart that one: akuda takeover %s --auto off\n", name, name)
		return
	}
	if _, err := standby.At(name).Setup(); err != nil {
		fail(exitNotFound, fmt.Errorf("this server has no standby of %s: %w", name, err))
	}
	if err := takeOver(ctx, name, *acceptLoss, *asJSON, nil); err != nil {
		fail(exitCode(err), err)
	}
}

// takeOver makes this server's standby the database, and takes its first base backup.
func takeOver(ctx context.Context, name string, acceptLoss, asJSON bool, lastLook func() error) error {
	if stop := os.Getenv("AKUDA_TEST_DIE_AT"); stop != "" { // for the tests: like a kill at that step
		standby.Step = func(step string) {
			if step == stop {
				syscall.Kill(os.Getpid(), syscall.SIGKILL)
				select {}
			}
		}
	}
	s, err := standby.At(name).Setup()
	if err != nil {
		return err
	}
	r := standbyRunner()
	r.Gateway, r.LastLook = gatewayURL(), lastLook
	options, err := readOptions(name, s.Kit, "", "")
	if err != nil {
		return err
	}
	signer, err := store.NewSigner(options.Key)
	if err != nil {
		return err
	}
	t, err := r.Takeover(ctx, name, signer, acceptLoss)
	if err != nil {
		return fmt.Errorf("%w\nakuda takeover %s can be run again", err, name)
	}
	url := client.URLs([]string{s.Link.Clients, address(t.Port)}, "", name+".crt")
	if !asJSON {
		sec := t.Seconds
		fmt.Printf("%s runs on this server now: machine %s, lineage %s\nit has all WAL that was received, up to %s\n", name, t.Machine, t.Lineage, t.ReplayedTo)
		fmt.Printf("%.1f s: checked at %.1f, old server shut out at %.1f, awake at %.1f, replayed at %.1f, promoted at %.1f, recorded at %.1f\n",
			sec.Total, sec.Check, sec.Fence, sec.Wake, sec.Replay, sec.Promote, sec.Records)
		fmt.Printf("callers:     %s\nconnection:  %s\nThe password is the one it had.\n", t.Port.Callers(), url)
	}
	if !t.Waited {
		log("warning: the zero-loss mode was not on at the end of the received WAL. Commits after that were confirmed without this server, and are lost if the old server is")
	}
	log("The database answers. Taking its first base backup: until that is done, it cannot be restored from the bucket")
	backup := time.Now()
	err = r.Backup(ctx, t)
	if asJSON {
		printJSON(struct {
			standby.Taken
			URL    string  `json:"url"`
			Backup float64 `json:"backup_seconds"`
		}{t, url, time.Since(backup).Seconds()})
	}
	if err != nil {
		return fmt.Errorf("%s runs, but %w\nThe guest service tries again by itself, and akuda backup %s does it now", name, err, name)
	}
	if !asJSON {
		fmt.Printf("first base backup: done in %.1f s\nThe zero-loss mode is off until this database has a second server again\n", time.Since(backup).Seconds())
	}
	return nil
}

// runReceiver and runKeeper are what the services of a standby run.
func runReceiver(name string) {
	err := standby.At(name).Receive() // does not return if it goes well
	if errors.Is(err, standby.ErrFenced) {
		fail(standby.ExitFenced, err)
	}
	fail(exitFailed, err)
}

func runKeeper(ctx context.Context, name string) {
	r := standby.Runner{Machines: openMachines(), Log: log, Host: host}
	err := r.Keep(ctx, name)
	if errors.Is(err, standby.ErrFenced) {
		fail(standby.ExitFenced, err)
	}
	if err != nil && ctx.Err() == nil {
		fail(exitFailed, err)
	}
}

// runAuto is what the service of the automatic takeover runs.
func runAuto(ctx context.Context, name string) {
	r := standby.Runner{Machines: openMachines(), Log: log}
	err := r.Auto(ctx, name, func(ctx context.Context, lastLook func() error) error {
		return takeOver(ctx, name, false, false, lastLook)
	})
	if errors.Is(err, standby.ErrNotAuto) {
		fail(standby.ExitFenced, err)
	}
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		fail(exitFailed, err)
	}
	os.Exit(standby.ExitFenced) // its work is done, and the service is not started again
}
