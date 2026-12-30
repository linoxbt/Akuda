package main

import (
	"context"
	"flag"
	"fmt"
	"time"

	"github.com/linoxbt/akuda/internal/status"
)

func runStatus(ctx context.Context, name string, args []string) {
	flags := flag.NewFlagSet("status", flag.ContinueOnError)
	asJSON := flags.Bool("json", false, "print the result as JSON")
	parse(flags, args)
	r, err := status.Get(ctx, openBucket(), openCopy(), openMachines(), name)
	if err != nil {
		fail(exitCode(err), err)
	}
	if *asJSON {
		printJSON(r)
		return
	}
	fmt.Printf("%s: %s\n", r.Name, r.State)
	line := func(name, format string, args ...any) {
		fmt.Printf("  %-9s "+format+"\n", append([]any{name}, args...)...)
	}
	if r.Reason != "" {
		line("reason", "%s", r.Reason)
	}
	if l := r.Standby; l != nil {
		if l.Receiving > 0 {
			line("receiver", "connected for %.0f s, last segment %s", l.Receiving, l.Last)
		} else {
			line("receiver", "not connected, last segment %s", l.Last)
		}
		line("standby", "%s, %d segments to replay, %d sleeps", l.Phase, l.Waiting, l.Sleeps)
		if l.Automatic {
			line("takeover", "by itself, once the first server has not answered for 6 s")
		} else {
			line("takeover", "only when you run akuda takeover %s", r.Name)
		}
		if l.Room.Pool > 0 {
			line("server", "%.1f of %.1f GiB of the pool free, %.1f GiB of memory free", float64(l.Room.PoolFree)/(1<<30), float64(l.Room.Pool)/(1<<30), float64(l.Room.MemoryFree)/(1<<30))
		}
		line("primary", "on another server. Ask there for the rest")
		return
	}
	if z := r.ZeroLoss; z != nil {
		switch {
		case z.On && z.Confirms():
			line("zero loss", "on, every confirmed commit is on the second server too")
		case z.On:
			line("zero loss", "on, but the second server does not confirm")
		default:
			line("zero loss", "prepared, and not on")
		}
	}
	switch {
	case r.AtRisk == nil:
		line("at risk", "not known")
	case *r.AtRisk == 0:
		line("at risk", "0 s, every commit is in the bucket")
	default:
		line("at risk", "%.1f s of writes", *r.AtRisk)
	}
	line("window", "%s", r.Window())
	backups := fmt.Sprint(r.Backups)
	if r.LastBackup != nil {
		backups += ", the last finished at " + r.LastBackup.UTC().Format(time.RFC3339)
	}
	line("backups", "%s", backups)
	if c := r.Copy; c != nil {
		line("copy", "%s", c)
	}
	running := "running"
	if !r.Running {
		running = "not running"
	}
	line("machine", "%s, %s", r.Machine, running)
	line("lineage", "%s", r.Lineage)
	if g := r.Guest; g != nil && g.DiskSize > 0 {
		line("disk", "%.1f of %.1f GiB free", float64(g.DiskFree)/(1<<30), float64(g.DiskSize)/(1<<30))
	}
	if r.Port == nil {
		line("port", "none")
	} else {
		to := "nowhere"
		if r.Port.To != nil {
			to = r.Port.To.Machine
		}
		line("port", "%s, to %s, open to %s", address(*r.Port), to, r.Port.Callers())
	}
	for _, w := range r.Warnings {
		line("warning", "%s", w)
	}
}
