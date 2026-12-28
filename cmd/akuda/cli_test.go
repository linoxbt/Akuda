package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// Without a choice, every address could reach the port.
func TestWhoMayConnectMustBeSaid(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.stopped()
	for name, args := range map[string][]string{
		"create":  {"create", "other", "--kit", r.path("other.json"), "--kit-saved"},
		"fork":    {"fork", "shop", "--name", "copy"},
		"restore": {"restore", "shop", "--latest", "--kit", r.path("kit.json")},
		"both":    {"fork", "shop", "--name", "copy", "--from", onlyMe, "--public"},
	} {
		code, _, said := r.akuda(args...)
		if code != exitBadInput {
			t.Errorf("%s: exit code %d", name, code)
		}
		want(t, name, said, "--from", "--public")
	}
	r.world(func(w *world) {
		if len(w.Calls) > 0 {
			t.Errorf("it had called virtax: %q", w.Calls)
		}
	})
}

func TestFromAppliesToAnExistingPort(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, says string
		flags      []string
		from       string
	}{
		{"another address", "198.51.100.9/32", []string{"--from", "198.51.100.9/32"}, "198.51.100.9/32"},
		{"two blocks", "198.51.100.0/24, 203.0.113.7/32", []string{"--from", "203.0.113.7/32", "--from", "198.51.100.9/24"}, "203.0.113.7/32 198.51.100.0/24"},
		{"everyone", "everyone", []string{"--public"}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t)
			r.stopped()
			code, out, said := r.restore(append(c.flags, "--latest")...)
			if code != 0 {
				t.Fatalf("exit code %d: %s", code, said)
			}
			r.world(func(w *world) {
				if got := strings.Join(w.Ports[0].From, " "); got != c.from {
					t.Errorf("the port lets in %q", got)
				}
				// Never a moment in which the old list leads to the new database.
				all := strings.Join(w.Calls, "\n")
				if a, b := strings.Index(all, "port allow"), strings.Index(all, "port route"); a < 0 || b < a {
					t.Errorf("the port was routed before its callers were set:\n%s", all)
				}
			})
			want(t, "restore", out, "callers:", strings.Split(c.says, ", ")[0])
		})
	}
}

func TestCallersThatDoNotChange(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.stopped()
	r.world(func(w *world) { w.IgnoreAllow = true })
	code, _, said := r.restore("--latest", "--from", "198.51.100.9/32")
	if code == 0 {
		t.Error("it reported success")
	}
	want(t, "restore", said, "prt_shop", onlyMe)
	r.world(func(w *world) {
		if w.Ports[0].To["machine"] != ownerID {
			t.Error("the port leads to the new database, with the wrong callers")
		}
	})
}

func TestClientsAreNotSuperusers(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	_, out, said := r.akuda("create", "other", "--kit", r.path("other.json"), "--kit-saved", "--from", onlyMe)
	want(t, "create", out, "postgres://app:", "/app\n")
	_, out, said2 := r.akuda("fork", "shop", "--name", "copy", "--from", onlyMe)
	want(t, "fork", out, "postgres://app:", "/app\n")
	if strings.Contains(out+said+said2, "postgres://postgres") {
		t.Error("a connection is for the superuser")
	}
	r.world(func(w *world) {
		all := strings.Join(w.Calls, "\n")
		if strings.Contains(all, "alter role postgres") || !strings.Contains(all, "alter role app password") {
			t.Error("the fork's new password is not that of its client role")
		}
	})
}

// lose does the write and cuts the connection in place of an answer.
func lose(b *fakeBucket, w http.ResponseWriter, key string, body []byte) bool {
	b.objects[key] = fakeObject{body: body}
	panic(http.ErrAbortHandler)
}

func TestWriteWhoseAnswerIsLost(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.stopped()
	r.bucket.onPut(func(b *fakeBucket, w http.ResponseWriter, key string, body []byte) bool {
		return key == record && lose(b, w, key, body)
	})
	code, out, said := r.restore("--latest", "--from", onlyMe)
	if r.current() == oldLin {
		t.Fatal("the fake did not write")
	}
	if code != 0 {
		t.Errorf("exit code %d: %s", code, said)
	}
	if strings.Contains(said, "unchanged") {
		t.Errorf("it calls the record unchanged: %s", said)
	}
	want(t, "restore", out, r.current())
	r.world(func(w *world) {
		if w.Ports[0].To["machine"] == ownerID {
			t.Error("the port still leads to the old machine")
		}
	})
}

func TestWriteThatFailsOnceIsTriedAgain(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.stopped()
	tries := map[string]int{}
	r.bucket.onPut(func(_ *fakeBucket, w http.ResponseWriter, key string, _ []byte) bool {
		if tries[key]++; tries[key] == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return true
		}
		return false
	})
	code, _, said := r.restore("--latest", "--from", onlyMe)
	if code != 0 || r.current() == oldLin {
		t.Errorf("exit code %d, current %s: %s", code, r.current(), said)
	}
}

func TestWriteThatNobodyCanCheck(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.stopped()
	away := false
	r.bucket.onPut(func(b *fakeBucket, w http.ResponseWriter, key string, body []byte) bool {
		if key != record {
			return false
		}
		away = true
		return lose(b, w, key, body)
	})
	r.bucket.onGet(func(w http.ResponseWriter, key string) bool {
		if away {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		return away
	})
	code, _, said := r.restore("--latest", "--from", onlyMe)
	if code != exitUnavailable {
		t.Errorf("exit code %d", code)
	}
	if strings.Contains(said, "unchanged") {
		t.Error("it calls the record unchanged")
	}
	want(t, "restore", said, "not known", "akuda status shop")
}

func TestUnchangedIsCheckedFirst(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.stopped()
	r.world(func(w *world) { w.VerifyLost = true })
	// Somebody else restores it meanwhile.
	r.bucket.onPut(func(b *fakeBucket, _ http.ResponseWriter, key string, _ []byte) bool {
		if strings.Contains(key, "/machines/") {
			o := b.objects[record]
			b.objects[record] = fakeObject{body: []byte(strings.Replace(string(o.body), `"current_lineage":"`+oldLin, `"current_lineage":"lin_01BBBBBBBBBBBBBBBBBBBBBBBB`, 1))}
		}
		return false
	})
	code, _, said := r.restore("--latest", "--from", onlyMe)
	if code == 0 || strings.Contains(said, "unchanged") {
		t.Errorf("exit code %d: %s", code, said)
	}
	want(t, "restore", said, "lin_01BBBBBBBBBBBBBBBBBBBBBBBB")
}

func TestRestoreBesideARunningOriginal(t *testing.T) {
	t.Parallel()
	for _, phase := range []string{"running", "paused"} {
		r := newRig(t)
		r.world(func(w *world) { w.Machines[ownerID].Phase = phase })
		code, _, said := r.restore("--latest", "--from", onlyMe)
		if code != exitNotNow {
			t.Errorf("%s: exit code %d: %s", phase, code, said)
		}
		want(t, phase, said, ownerID, "--replace", "other servers")
		r.world(func(w *world) {
			if len(w.Machines) != 1 || w.Machines[ownerID].Phase != phase {
				t.Errorf("%s: it made or stopped a machine", phase)
			}
		})
	}
}

func TestReplaceStopsTheOriginal(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	code, out, said := r.restore("--latest", "--from", onlyMe, "--replace")
	if code != 0 {
		t.Fatalf("exit code %d: %s", code, said)
	}
	want(t, "restore", out+said, ownerID, "other servers")
	r.world(func(w *world) {
		all := strings.Join(w.Calls, "\n")
		if w.Machines[ownerID] == nil || w.Machines[ownerID].Phase != "stopped" {
			t.Error("the original is not there, stopped")
		}
		if strings.Contains(all, "--force") {
			t.Error("it was not asked to shut down")
		}
		if stop, create := strings.Index(all, "machine stop "+ownerID), strings.Index(all, "machine create"); stop < 0 || create < stop {
			t.Errorf("the new machine was made before the original stopped:\n%s", all)
		}
	})
}

// Confirmed writes would be missing, although the original still has them.
func TestReplaceNeedsAllWritesInTheBucket(t *testing.T) {
	t.Parallel()
	for name, lsn := range map[string]string{"a segment is missing": "0/7000028", "it was killed": ""} {
		r := newRig(t)
		r.world(func(w *world) { w.StopLSN = lsn })
		code, _, said := r.restore("--latest", "--from", onlyMe, "--replace")
		if code != exitNotNow {
			t.Errorf("%s: exit code %d: %s", name, code, said)
		}
		r.world(func(w *world) {
			if len(w.Machines) != 1 || w.Machines[ownerID].Phase != "running" {
				t.Errorf("%s: the original does not run again, or a machine was made", name)
			}
		})
	}
}

func TestFailedReplaceStartsTheOriginalAgain(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.world(func(w *world) { w.VerifyLost = true })
	code, _, said := r.restore("--latest", "--from", onlyMe, "--replace")
	if code == 0 || r.current() != oldLin {
		t.Errorf("exit code %d, current %s", code, r.current())
	}
	want(t, "restore", said, "unchanged", ownerID)
	r.world(func(w *world) {
		if w.Machines[ownerID].Phase != "running" {
			t.Error("the original does not run again")
		}
	})
}

func TestOriginalThatComesBackDuringTheRestore(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.world(func(w *world) { w.Revive = true })
	code, _, said := r.restore("--latest", "--from", onlyMe, "--replace")
	if code != exitNotNow || r.current() != oldLin {
		t.Errorf("exit code %d, current %s: %s", code, r.current(), said)
	}
}

func TestTargetThatIsNotReachedHasItsOwnExitCode(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.stopped()
	r.world(func(w *world) { w.NotReached = true })
	code, _, said := r.restore("--latest", "--from", onlyMe)
	if code != 11 {
		t.Errorf("exit code %d: %s", code, said)
	}
}

func TestCheckThatCouldNotRun(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.stopped()
	r.world(func(w *world) { w.VerifyLost = true })
	code, _, said := r.restore("--latest", "--from", onlyMe)
	if code != exitFailed || strings.Contains(said, "verification failed") {
		t.Errorf("exit code %d: %s", code, said)
	}
	want(t, "restore", said, "could not be run")
}

func TestDryRunAsJSON(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	code, out, said := r.restore("--latest", "--dry-run", "--json")
	var plan map[string]any
	if err := json.Unmarshal([]byte(out), &plan); err != nil || code != 0 {
		t.Fatalf("exit code %d, %v: %s%s", code, err, out, said)
	}
	for field, value := range map[string]any{"database": shopID, "from_lineage": oldLin, "backup": "base_000000010000000000000002", "through": "000000010000000000000005", "missing": nil, "target": nil} {
		if got, there := plan[field]; !there || got != value {
			t.Errorf("%s is %v", field, got)
		}
	}
	if plan["window_from"] == nil || plan["window_to"] == nil {
		t.Errorf("no window: %s", out)
	}
}
