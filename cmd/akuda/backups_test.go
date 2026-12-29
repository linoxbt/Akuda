package main

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/linoxbt/akuda/internal/store"
)

const oldRoot = "akuda/v1/lineages/" + oldLin + "/"

// signed gives the rig's database the records that akuda create writes now.
func (r *rig) signed() *rig {
	r.t.Helper()
	var endpoint string
	for _, v := range r.env {
		if e, ok := strings.CutPrefix(v, "R2_ENDPOINT="); ok {
			endpoint = e
		}
	}
	b, err := store.NewBucket(endpoint, "bucket", "id", "secret")
	if err != nil {
		r.t.Fatal(err)
	}
	s, err := store.NewSigner(strings.Repeat("a1", 32))
	if err != nil {
		r.t.Fatal(err)
	}
	d, _, err := b.GetDatabase(context.Background(), shopID)
	if err == nil {
		err = b.SignHistory(context.Background(), d, s)
	}
	if err != nil {
		r.t.Fatal(err)
	}
	return r
}

func (r *rig) set(key, body string, at time.Time) {
	r.bucket.mu.Lock()
	defer r.bucket.mu.Unlock()
	r.bucket.objects[key] = fakeObject{[]byte(body), at}
}

func (r *rig) unset(prefix string) {
	r.bucket.mu.Lock()
	defer r.bucket.mu.Unlock()
	maps.DeleteFunc(r.bucket.objects, func(k string, _ fakeObject) bool { return strings.HasPrefix(k, prefix) })
}

func (r *rig) has(key string) bool {
	r.bucket.mu.Lock()
	defer r.bucket.mu.Unlock()
	_, ok := r.bucket.objects[key]
	return ok
}

// second gives the rig a second bucket with everything that the first has now.
func (r *rig) second() *fakeBucket {
	b := &fakeBucket{objects: maps.Clone(r.bucket.objects)}
	server := httptest.NewServer(b)
	r.t.Cleanup(server.Close)
	r.env = append(r.env, "R2_COPY_ENDPOINT="+server.URL, "R2_COPY_BUCKET=bucket", "R2_COPY_KEY_ID=id2", "R2_COPY_SECRET=secret2")
	return b
}

func TestAFalseRecordIsNotBelieved(t *testing.T) {
	const evil = "lin_01EEEEEEEEEEEEEEEEEEEEEEEE"
	for name, c := range map[string]struct {
		change func(r *rig)
		says   string
	}{
		"gone": {func(r *rig) { r.unset(record) }, "is gone from the bucket"},
		"another lineage": {func(r *rig) {
			r.set(record, `{"id":"`+shopID+`","name":"shop","cpus":1,"memory":"1G","data_disk":"5G","current_lineage":"`+evil+`","history":[{"lineage":"`+evil+`","from":"2026-01-01T00:00:00Z"}]}`, time.Now())
			r.set("akuda/v1/lineages/"+evil+"/meta.json", `{"id":"`+evil+`","db":"`+shopID+`","owner_machine":"mch_evil","reason":"restore","created_at":"2026-01-01T00:00:00Z","signature":"00"}`, time.Now())
			r.set("akuda/v1/lineages/"+evil+"/current.json", `{"db":"`+shopID+`","lineage":"`+evil+`","from":"2099-01-01T00:00:00Z","signature":"00"}`, time.Now())
		}, "somebody changed it"},
		"damaged": {func(r *rig) { r.set(record, "{", time.Now()) }, "somebody changed it"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t).signed()
			r.stopped()
			c.change(r)
			code, _, said := r.restore("--latest", "--from", onlyMe)
			if code != 0 {
				t.Fatalf("exit code %d: %s", code, said)
			}
			want(t, "the restore", said, c.says, "using base_000000010000000000000002")
			if now := r.current(); now == oldLin || now == evil || now == "" {
				t.Errorf("the current lineage is %q", now)
			}
			// The new record and the signed ones agree, so the next restore has nothing to say.
			if code, _, said := r.restore("--latest", "--dry-run"); strings.Contains(said, "warning") {
				t.Errorf("exit code %d: %s", code, said)
			}
		})
	}
}

func TestForgedBackupsCanBeLeftOut(t *testing.T) {
	t.Parallel()
	r := newRig(t).signed()
	r.stopped()
	before := time.Now().Add(-10 * time.Minute)
	r.set(oldRoot+"walg/basebackups_005/base_000000010000000000000003_backup_stop_sentinel.json", "forged", time.Now())
	r.set(oldRoot+"walg/wal_005/000000020000000000000009.zst", "forged", time.Now())
	target := time.Now().Add(-56 * time.Minute).UTC().Format(time.RFC3339)
	if code, _, _ := r.restore("--at", target, "--from", onlyMe); code == 0 {
		t.Error("the forged objects do no harm, so this shows nothing")
	}
	code, _, said := r.restore("--at", target, "--from", onlyMe, "--stored-before", before.Format(time.RFC3339))
	if code != 0 {
		t.Errorf("exit code %d: %s", code, said)
	}
	if code, _, said := r.restore("--latest", "--from", onlyMe, "--stored-before", before.Format(time.RFC3339)); code != exitBadInput {
		t.Errorf("with --latest: exit code %d: %s", code, said)
	}
}

func TestRestoreFromTheSecondBucket(t *testing.T) {
	t.Parallel()
	r := newRig(t).signed()
	r.stopped()
	if code, _, said := r.restore("--latest", "--from", onlyMe, "--from-copy"); code != exitBadInput {
		t.Errorf("without a second bucket: exit code %d: %s", code, said)
	}
	r.second()
	r.unset("akuda/v1/")
	if code, _, _ := r.restore("--latest", "--from", onlyMe); code != exitNotFound {
		t.Errorf("from the empty first bucket: exit code %d", code)
	}
	code, _, said := r.restore("--latest", "--from", onlyMe, "--from-copy")
	if code != 0 {
		t.Fatalf("exit code %d: %s", code, said)
	}
	r.bucket.mu.Lock()
	defer r.bucket.mu.Unlock()
	machines := 0
	for k, o := range r.bucket.objects {
		if strings.HasPrefix(k, "akuda/v1/machines/") {
			machines++
			want(t, k, string(o.body), `"read_from":"copy"`, oldLin)
		}
	}
	if _, ok := r.bucket.objects[record]; !ok || machines != 1 {
		t.Errorf("the first bucket has a record: %v, and %d machines", ok, machines)
	}
}

// aged is a database with a backup of 10 days ago, one of 5 days ago, and WAL of each.
func aged(t *testing.T) *rig {
	r := newRig(t)
	r.unset(oldRoot + "walg/")
	day := func(n int) time.Time { return time.Now().UTC().AddDate(0, 0, -n) }
	var d map[string]any
	json.Unmarshal(r.bucket.objects[record].body, &d)
	d["history"] = []any{map[string]any{"lineage": oldLin, "from": day(11)}}
	raw, _ := json.Marshal(d)
	r.set(record, string(raw), day(11))
	for i := 1; i <= 11; i++ { // segment i+1 is from 11-i days ago
		r.set(fmt.Sprintf("%swalg/wal_005/0000000100000000%08X.zst", oldRoot, i+1), "wal", day(11-i))
	}
	for name, n := range map[string]int{"000000010000000000000002": 10, "000000010000000000000007": 5, "000000010000000000000009": 3} {
		base := oldRoot + "walg/basebackups_005/base_" + name
		r.set(base+"/tar_partitions/part_001.tar.zst", "data", day(n))
		r.set(base+"_backup_stop_sentinel.json", fmt.Sprintf(`{"StartWalFileName":%q,"EndWalFileName":%q,"FinishTime":%q}`, name, name, day(n).Format(time.RFC3339)), day(n))
	}
	return r.signed()
}

func (r *rig) prune(args ...string) (int, string) {
	code, out, said := r.akuda(append([]string{"prune", "shop", "--kit", r.path("kit.json"), "--keep", "4d"}, args...)...)
	return code, out + said
}

func TestPrune(t *testing.T) {
	t.Parallel()
	r := aged(t)
	r.stopped()
	n := len(r.bucket.objects)
	code, said := r.prune()
	if code != 0 || len(r.bucket.objects) != n {
		t.Fatalf("a look: exit code %d, %d objects of %d: %s", code, len(r.bucket.objects), n, said)
	}
	want(t, "a look", said, "keeps base_000000010000000000000007 and all after it", "would delete 1 old backups, 7 objects", "nothing was deleted")
	if code, said := r.prune("--yes"); code != 0 {
		t.Fatalf("exit code %d: %s", code, said)
	}
	for name, stays := range map[string]bool{
		"walg/basebackups_005/base_000000010000000000000002_backup_stop_sentinel.json":       false,
		"walg/basebackups_005/base_000000010000000000000002/tar_partitions/part_001.tar.zst": false,
		"walg/wal_005/000000010000000000000006.zst":                                          false,
		"walg/wal_005/000000010000000000000007.zst":                                          true,
		"walg/basebackups_005/base_000000010000000000000007_backup_stop_sentinel.json":       true,
		"walg/basebackups_005/base_000000010000000000000009/tar_partitions/part_001.tar.zst": true,
		"current.json": true,
		"meta.json":    true,
	} {
		if r.has(oldRoot+name) != stays {
			t.Errorf("%s: there %v, want %v", name, !stays, stays)
		}
	}
	ago := func(n int) string { return time.Now().AddDate(0, 0, -n).UTC().Format(time.RFC3339) }
	if code, _, said := r.restore("--at", ago(4), "--dry-run"); code != 0 {
		t.Errorf("the start of the window: exit code %d: %s", code, said)
	}
	if code, _, said := r.restore("--at", ago(8), "--dry-run"); code != exitBadInput {
		t.Errorf("before the window: exit code %d: %s", code, said)
	}
}

func TestPruneLeavesWhatIsLockedOrRead(t *testing.T) {
	t.Parallel()
	r := aged(t)
	n := len(r.bucket.objects)
	r.bucket.locked = true
	code, said := r.prune("--yes")
	if code != 0 || len(r.bucket.objects) != n {
		t.Errorf("locked: exit code %d, %d objects of %d: %s", code, len(r.bucket.objects), n, said)
	}
	want(t, "locked", said, "deleted 0 of 1 old backups", "lock keeps the rest")
	r.bucket.locked = false
	r.set("akuda/v1/machines/mch_drill.json", `{"machine":"mch_drill","own":null,"read":["`+oldLin+`"],"read_until":"2099-01-01T00:00:00Z"}`, time.Now())
	code, said = r.prune("--yes")
	if code != 0 || len(r.bucket.objects) != n+1 {
		t.Errorf("read: exit code %d, %d objects of %d: %s", code, len(r.bucket.objects), n+1, said)
	}
	want(t, "read", said, "keeps everything: machine mch_drill may read it")
}

func TestLockCheck(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	if code, out, _ := r.akuda("lock-check"); code != exitNotNow || !strings.Contains(out, "NOT locked") {
		t.Errorf("exit code %d: %s", code, out)
	}
	r.bucket.locked = true
	if code, out, _ := r.akuda("lock-check"); code != 0 || !strings.HasPrefix(out, "locked") {
		t.Errorf("exit code %d: %s", code, out)
	}
}

func TestWatchAlerts(t *testing.T) {
	t.Parallel()
	r := newRig(t).signed()
	r.file("alerts", "")
	r.world(func(w *world) { w.VerifyLost = true }) // so that drills fail
	cmd := exec.Command(program, "watch", "shop", "--kit", r.path("kit.json"), "--every", "1s", "--drill-every", "2s",
		"--alert", `printf '%s %s|' "$AKUDA_ALERT" "${R2_SECRET-no key}" >>`+r.path("alerts")+` && cat >>`+r.path("alerts"))
	cmd.Env, cmd.Dir = r.env, r.dir
	log, _ := os.Create(r.path("log"))
	cmd.Stderr = log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait()
	defer cmd.Process.Signal(syscall.SIGTERM)
	alerted := func(text string) {
		t.Helper()
		for end := time.Now().Add(40 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if raw, _ := os.ReadFile(r.path("alerts")); strings.Contains(string(raw), text) {
				return
			}
		}
		raw, _ := os.ReadFile(r.path("alerts"))
		said, _ := os.ReadFile(r.path("log"))
		t.Fatalf("no alert %q in:\n%s\n%s", text, raw, said)
	}
	alerted("drill-failed no key|akuda: shop FAILED a drill")
	r.stopped()
	alerted("not-protected no key|akuda: shop is LAGGING: ")
	raw, _ := os.ReadFile(r.path("alerts"))
	if n := strings.Count(string(raw), "drill-failed"); n != 1 {
		t.Errorf("%d alerts for the drills that failed, want 1 within the hour:\n%s", n, raw)
	}
}
