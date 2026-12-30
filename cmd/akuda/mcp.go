package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const kitEnding = ".recovery.json"

const mcpInstructions = `Akuda keeps Postgres databases on this server backed up in a bucket, and restores them.
Look with list_databases and status before you change anything. "PROTECTED" means that recent writes are in the bucket.
Call drill to prove that a database can be restored: it restores a copy, checks it and removes it.
Before a restore, call plan_restore and tell the user which time it would go back to, and what would be lost.
A tool that is not listed was not allowed by the person who runs this server. Nothing here deletes a database or a backup,
stops a running database, or shows a key or a password. Say so if you are asked for that, and leave it to the user.`

// agent is what an AI agent can ask for. Every tool runs this same program again with
// the command that a person would type, so an agent gets the same checks and no others.
type agent struct {
	program string
	kits    string   // the folder with the recovery kits
	callers []string // --from or --public, chosen by the operator and never by the agent
	changes sync.Mutex
	running sync.WaitGroup
}

type database struct {
	Database string `json:"database" jsonschema:"the database's name, as list_databases gives it"`
}

type databaseAt struct {
	Database string `json:"database" jsonschema:"the database's name, as list_databases gives it"`
	At       string `json:"at,omitempty" jsonschema:"go back to this time, with a zone, such as 2026-12-30T14:32:07+01:00. Leave it out for the latest state"`
}

type forkOf struct {
	Database string `json:"database" jsonschema:"the database's name, as list_databases gives it"`
	Name     string `json:"name" jsonschema:"a new name for the fork: small letters, digits and dashes"`
}

func runMCP(args []string) {
	flags := flag.NewFlagSet("mcp", flag.ContinueOnError)
	kits := flags.String("kits", ".", "`folder` with the recovery kits, each called NAME"+kitEnding)
	allowFork := flags.Bool("allow-fork", false, "let the agent make forks")
	allowRestore := flags.Bool("allow-restore", false, "let the agent restore a database that does not run here")
	var who access
	who.flags(flags)
	parse(flags, args)
	if *allowFork || *allowRestore {
		who.check()
	} else if len(who.from) > 0 || who.public {
		fail(exitBadInput, errors.New("--from and --public are for --allow-fork and --allow-restore: without them the agent opens no port"))
	}
	program, err := os.Executable()
	if err != nil {
		fail(exitFailed, err)
	}
	folder, err := filepath.Abs(*kits)
	if err != nil {
		fail(exitFailed, err)
	}
	a := &agent{program: program, kits: folder}
	for _, block := range who.from {
		a.callers = append(a.callers, "--from", block)
	}
	if who.public {
		a.callers = []string{"--public"}
	}

	// The agent can go away while a restore runs. What was begun then still ends.
	signal.Ignore(syscall.SIGPIPE)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err = a.server(*allowFork, *allowRestore).Run(ctx, &mcp.StdioTransport{})
	a.running.Wait()
	if err != nil && ctx.Err() == nil {
		fail(exitFailed, err)
	}
}

func (a *agent) server(allowFork, allowRestore bool) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "akuda", Title: "Akuda", Version: "1"}, &mcp.ServerOptions{Instructions: mcpInstructions})
	no := false
	looks := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &no}
	adds := &mcp.ToolAnnotations{DestructiveHint: &no, OpenWorldHint: &no}

	mcp.AddTool(s, &mcp.Tool{Name: "list_databases", Annotations: looks,
		Description: "Lists the databases whose recovery kits are on this server. Changes nothing."},
		func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
			return a.list()
		})
	mcp.AddTool(s, &mcp.Tool{Name: "status", Annotations: looks,
		Description: "Says whether a database is PROTECTED, LAGGING or UNPROTECTED, how many seconds of writes are at risk, its backups, and the times it can be restored to. Changes nothing."},
		func(ctx context.Context, r *mcp.CallToolRequest, in database) (*mcp.CallToolResult, any, error) {
			return a.run(ctx, r, false, in.Database, "status")
		})
	mcp.AddTool(s, &mcp.Tool{Name: "plan_restore", Annotations: looks,
		Description: "Says what a restore would use and which times are possible, without restoring. Changes nothing."},
		func(ctx context.Context, r *mcp.CallToolRequest, in databaseAt) (*mcp.CallToolResult, any, error) {
			return a.run(ctx, r, false, in.Database, "restore", append(target(in.At), a.kit(in.Database), "--dry-run")...)
		})
	mcp.AddTool(s, &mcp.Tool{Name: "backup", Annotations: adds,
		Description: "Takes a full backup now, for example before a risky change. Adds a backup and removes none."},
		func(ctx context.Context, r *mcp.CallToolRequest, in database) (*mcp.CallToolResult, any, error) {
			return a.run(ctx, r, true, in.Database, "backup")
		})
	mcp.AddTool(s, &mcp.Tool{Name: "drill", Annotations: adds,
		Description: "Proves that a database can be restored: restores a copy that nobody can connect to, checks every table and index, and removes the copy. Takes a minute or more. The database runs on."},
		func(ctx context.Context, r *mcp.CallToolRequest, in databaseAt) (*mcp.CallToolResult, any, error) {
			args := []string{a.kit(in.Database)}
			if in.At != "" {
				args = append(args, "--at="+in.At)
			}
			return a.run(ctx, r, true, in.Database, "drill", args...)
		})
	if allowFork {
		mcp.AddTool(s, &mcp.Tool{Name: "fork", Annotations: adds,
			Description: "Makes a running copy of a database, to try something on. It cannot write to the database's backups. Its connection line has a password, so it is written to a file on the server and not shown. Only the user can remove the fork."},
			a.fork)
	}
	if allowRestore {
		mcp.AddTool(s, &mcp.Tool{Name: "restore", Annotations: &mcp.ToolAnnotations{OpenWorldHint: &no},
			Description: "Brings a lost database back on a new machine, checks it, and opens its port. Call plan_restore first. Is refused while the original still runs on this server. If the original still runs on another server, the user must stop it there: ask."},
			func(ctx context.Context, r *mcp.CallToolRequest, in databaseAt) (*mcp.CallToolResult, any, error) {
				return a.run(ctx, r, true, in.Database, "restore", append(append(target(in.At), a.kit(in.Database)), a.callers...)...)
			})
	}
	return s
}

func target(at string) []string {
	if at == "" {
		return []string{"--latest"}
	}
	return []string{"--at=" + at}
}

func (a *agent) kit(name string) string { return "--kit=" + filepath.Join(a.kits, name+kitEnding) }

func (a *agent) list() (*mcp.CallToolResult, any, error) {
	files, err := os.ReadDir(a.kits)
	if err != nil {
		return nil, nil, err
	}
	names := []string{}
	for _, f := range files {
		if name, ok := strings.CutSuffix(f.Name(), kitEnding); ok && databaseName.MatchString(name) {
			names = append(names, name)
		}
	}
	return nil, map[string]any{"databases": names}, nil
}

func (a *agent) fork(ctx context.Context, r *mcp.CallToolRequest, in forkOf) (*mcp.CallToolResult, any, error) {
	if !databaseName.MatchString(in.Name) {
		return nil, nil, errors.New("a fork's name has up to 40 small letters, digits and dashes, and begins with a letter")
	}
	for _, ending := range []string{kitEnding, ".crt"} { // of another database or fork
		if _, err := os.Lstat(filepath.Join(a.kits, in.Name+ending)); err == nil {
			return nil, nil, fmt.Errorf("the name %s is taken: there is a file %s%s", in.Name, in.Name, ending)
		}
	}
	file := filepath.Join(a.kits, in.Name+".url")
	secret, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, nil, fmt.Errorf("the file for the fork's connection line: %w", err)
	}
	defer secret.Close()
	args := append([]string{"--name=" + in.Name, "--cert=" + filepath.Join(a.kits, in.Name+".crt")}, a.callers...)
	result, out, err := a.run(ctx, r, true, in.Database, "fork", args...)
	report, ok := out.(map[string]any)
	if err != nil || !ok {
		os.Remove(file)
		return result, nil, err
	}
	url, _ := report["url"].(string)
	delete(report, "url")
	delete(report, "password")
	if _, err := fmt.Fprintln(secret, url); err != nil {
		return nil, nil, fmt.Errorf("the fork runs, but its connection line could not be written to %s: %w", file, err)
	}
	report["connection_line_is_in"] = file
	return nil, report, nil
}

// run does `akuda COMMAND NAME ARGS --json` and returns what it printed.
func (a *agent) run(ctx context.Context, r *mcp.CallToolRequest, changes bool, name, command string, args ...string) (*mcp.CallToolResult, any, error) {
	if !databaseName.MatchString(name) {
		return nil, nil, errors.New("that is no database's name. list_databases has them")
	}
	if changes {
		if !a.changes.TryLock() {
			return nil, nil, errors.New("another backup, drill, fork or restore is still running. Nothing was done. Try again when it has ended")
		}
		defer a.changes.Unlock()
	}
	a.running.Add(1)
	defer a.running.Done()

	cmd := exec.Command(a.program, append(append([]string{command, name}, args...), "--json")...)
	cmd.Dir = a.kits
	var out bytes.Buffer
	cmd.Stdout = &out
	messages, err := cmd.StderrPipe()
	if err != nil {
		return nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	var said []string
	for lines := bufio.NewScanner(messages); lines.Scan(); {
		said = append(said, lines.Text())
		if token := r.Params.GetProgressToken(); token != nil {
			r.Session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{ProgressToken: token, Progress: float64(len(said)), Message: lines.Text()})
		}
	}
	err = cmd.Wait()
	var report map[string]any
	parsed := json.Unmarshal(out.Bytes(), &report) == nil
	if err != nil {
		text := strings.Join(said, "\n")
		if parsed { // a drill that failed says how far it came
			text += "\n" + out.String()
		}
		return nil, nil, fmt.Errorf("akuda %s failed (%v):\n%s", command, err, text)
	}
	if !parsed {
		return nil, nil, fmt.Errorf("akuda %s gave no answer that can be read", command)
	}
	return nil, report, nil
}
