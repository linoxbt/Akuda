package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// connect starts akuda mcp and speaks to it as an agent's program does.
func (r *rig) connect(args ...string) *mcp.ClientSession {
	r.t.Helper()
	raw, err := os.ReadFile(r.path("kit.json"))
	if err != nil {
		r.t.Fatal(err)
	}
	r.file("kits/shop"+kitEnding, string(raw))
	cmd := exec.Command(program, append([]string{"mcp", "--kits", r.path("kits")}, args...)...)
	cmd.Env, cmd.Dir = r.env, r.dir
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	r.t.Cleanup(cancel)
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { session.Close() })
	return session
}

// ask calls a tool and returns all that the agent gets to see.
func ask(t *testing.T, s *mcp.ClientSession, tool string, args map[string]any) (answer string, failed bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	result, err := s.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		return err.Error(), true
	}
	raw, _ := json.Marshal(result)
	return string(raw), result.IsError
}

func tools(t *testing.T, s *mcp.ClientSession) (names []string) {
	t.Helper()
	list, err := s.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	return names
}

func TestAgentToolsMustBeAllowed(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	always := []string{"backup", "drill", "list_databases", "plan_restore", "status"}
	if got := tools(t, r.connect()); !slices.Equal(got, always) {
		t.Errorf("without a flag: %q", got)
	}
	all := append([]string{"fork", "restore"}, always...)
	slices.Sort(all)
	if got := tools(t, r.connect("--allow-fork", "--allow-restore", "--from", onlyMe)); !slices.Equal(got, all) {
		t.Errorf("with both flags: %q", got)
	}
	s := r.connect()
	for _, tool := range []string{"restore", "fork", "prune"} {
		if answer, failed := ask(t, s, tool, map[string]any{"database": "shop", "name": "copy"}); !failed {
			t.Errorf("%s was not allowed and worked: %s", tool, answer)
		}
	}
}

func TestAgentPortsAreTheOperatorsChoice(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	for _, args := range [][]string{{"--allow-restore"}, {"--allow-fork"}, {"--from", onlyMe}, {"--allow-fork", "--from", onlyMe, "--public"}} {
		if code, _, said := r.akuda(append([]string{"mcp"}, args...)...); code != exitBadInput {
			t.Errorf("%q: exit code %d: %s", args, code, said)
		}
	}
	s := r.connect("--allow-fork", "--from", onlyMe)
	if answer, failed := ask(t, s, "fork", map[string]any{"database": "shop", "name": "copy", "from": "0.0.0.0/0"}); !failed {
		t.Errorf("the agent could say who may connect: %s", answer)
	}
}

func TestAgentLooks(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	s := r.connect()
	for tool, says := range map[string]string{"list_databases": `"shop"`, "status": `"state"`, "plan_restore": `"window_to"`} {
		args := map[string]any{"database": "shop"}
		if tool == "list_databases" {
			args = nil
		}
		answer, failed := ask(t, s, tool, args)
		if failed {
			t.Errorf("%s failed", tool)
		}
		want(t, tool, answer, says)
	}
	r.world(func(w *world) {
		for _, call := range w.Calls {
			if strings.Contains(call, "create") || strings.Contains(call, "remove") || strings.Contains(call, "stop") {
				t.Errorf("a look did: %s", call)
			}
		}
	})
}

// A name goes into a command and a path.
func TestAgentNamesAreChecked(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.file("kits/other.crt", "of another database")
	s := r.connect("--allow-fork", "--allow-restore", "--from", onlyMe)
	for _, name := range []string{"--replace", "../kit", "a b", "", "Shop", "shop;id"} {
		for _, tool := range []string{"status", "plan_restore", "drill", "restore"} {
			if answer, failed := ask(t, s, tool, map[string]any{"database": name}); !failed {
				t.Errorf("%s took %q: %s", tool, name, answer)
			}
		}
		if answer, failed := ask(t, s, "fork", map[string]any{"database": "shop", "name": name}); !failed {
			t.Errorf("fork took %q: %s", name, answer)
		}
	}
	if answer, failed := ask(t, s, "restore", map[string]any{"database": "shop", "at": "--replace"}); !failed {
		t.Errorf("a flag as the time was taken: %s", answer)
	}
	for _, taken := range []string{"other", "shop"} {
		if answer, failed := ask(t, s, "fork", map[string]any{"database": "shop", "name": taken}); !failed {
			t.Errorf("a fork took the name %s: %s", taken, answer)
		}
	}
	if raw, _ := os.ReadFile(r.path("kits/other.crt")); string(raw) != "of another database" {
		t.Error("a fork overwrote another database's certificate")
	}
	if r.current() != oldLin {
		t.Error("the database's record changed")
	}
}

func TestAgentDrillsAndForksWithoutSeeingSecrets(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	s := r.connect("--allow-fork", "--from", onlyMe)
	drill, failed := ask(t, s, "drill", map[string]any{"database": "shop"})
	if failed {
		t.Fatalf("drill: %s", drill)
	}
	want(t, "drill", drill, `"passed"`)
	answer, failed := ask(t, s, "fork", map[string]any{"database": "shop", "name": "copy"})
	if failed {
		t.Fatalf("fork: %s", answer)
	}
	line, err := os.ReadFile(r.path("kits/copy.url"))
	if err != nil {
		t.Fatal(err)
	}
	password, _, _ := strings.Cut(strings.TrimPrefix(string(line), "postgres://app:"), "@")
	if len(password) < 10 || strings.Contains(password, "/") {
		t.Fatalf("no connection line with a password in the file")
	}
	if info, _ := os.Stat(r.path("kits/copy.url")); info.Mode().Perm() != 0o600 {
		t.Errorf("others can read the connection line: %v", info.Mode())
	}
	for _, secret := range []string{password, strings.Repeat("a1", 32)} {
		if strings.Contains(answer+drill, secret) {
			t.Error("the agent was shown a password or the encryption key")
		}
	}
	want(t, "fork", answer, "copy.url")
}

func TestAgentRestoresOnlyWhatIsLost(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	s := r.connect("--allow-restore", "--from", onlyMe)
	if answer, failed := ask(t, s, "restore", map[string]any{"database": "shop"}); !failed || r.current() != oldLin {
		t.Fatalf("it restored beside a running original: %s", answer)
	}
	r.world(func(w *world) {
		if w.Machines[ownerID].Phase != "running" {
			t.Error("the agent stopped a running database")
		}
	})
	r.stopped()
	answer, failed := ask(t, s, "restore", map[string]any{"database": "shop"})
	if failed {
		t.Fatalf("restore: %s", answer)
	}
	want(t, "restore", answer, r.current(), onlyMe)
	if r.current() == oldLin {
		t.Error("nothing was restored")
	}
}

// The connection to the server breaks while a restore runs.
func TestAgentThatGoesAwayLeavesNothingHalfDone(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.stopped()
	s := r.connect("--allow-restore", "--from", onlyMe)
	begun := make(chan struct{})
	go func() {
		s.CallTool(context.Background(), &mcp.CallToolParams{Name: "restore", Arguments: map[string]any{"database": "shop"}})
	}()
	go func() {
		defer close(begun)
		for range 400 {
			made := false
			r.world(func(w *world) { made = len(w.Machines) > 1 })
			if made {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	<-begun
	s.Close()
	for range 400 {
		if r.current() != oldLin {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Error("the restore did not end")
}
