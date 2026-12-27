package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protowire"

	"github.com/linoxbt/akuda/internal/gateway"
)

func TestIsCopy(t *testing.T) {
	own := "lin_a"
	parent := gateway.Identity{Machine: "mch_a", Own: &own}
	for name, c := range map[string]struct {
		was, now gateway.Identity
		want     bool
	}{
		"a fork":                               {parent, gateway.Identity{Machine: "mch_b"}, true},
		"a fork with a record":                 {parent, gateway.Identity{Machine: "mch_b", Registered: true}, true},
		"a fork of a fork":                     {gateway.Identity{Machine: "mch_b"}, gateway.Identity{Machine: "mch_c"}, true},
		"the owner":                            {parent, parent, false},
		"the owner, whose record is not found": {parent, gateway.Identity{Machine: "mch_a"}, false},
		"an owner with another ID":             {parent, gateway.Identity{Machine: "mch_b", Own: &own}, false},
		"not known who it was":                 {gateway.Identity{}, gateway.Identity{Machine: "mch_b"}, false},
	} {
		if got := isCopy(c.was, c.now); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

func TestFields(t *testing.T) {
	configure := protowire.AppendString(protowire.AppendTag(nil, 1, protowire.BytesType), `{"gateway":"g"}`)
	configure = protowire.AppendString(protowire.AppendTag(configure, 2, protowire.BytesType), "mch_a")
	configure = protowire.AppendVarint(protowire.AppendTag(configure, 3, protowire.VarintType), 1)
	if text, _, err := fields(configure); err != nil || text != `{"gateway":"g"}` {
		t.Errorf("%q, %v", text, err)
	}
	if _, n, err := fields(nil); err != nil || n != hookBeforeCapture {
		t.Errorf("an empty message is moment 0, got %d, %v", n, err)
	}
	if _, n, err := fields(yes); err != nil || n != hookAfterStartFromPoint {
		t.Errorf("got %d, %v", n, err)
	}
	if _, _, err := fields([]byte{0xff}); err == nil {
		t.Error("a broken message was accepted")
	}
}

func TestConfigure(t *testing.T) {
	s := newService()
	for _, bad := range []string{"", "{}", `{"gateway":"g"}`, `{"gateway":"g","bucket":"b","backup_every":"1s"}`, `{"gateway":"g","bucket":"b","backup_every":"often"}`} {
		if s.configure(bad) == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
	if err := s.configure(`{"gateway":"g","bucket":"b"}`); err != nil || s.every != defaultBackupEvery {
		t.Errorf("%v, every %s", err, s.every)
	}
}

func TestNewestIn(t *testing.T) {
	page := `<ListBucketResult><IsTruncated>true</IsTruncated><NextContinuationToken>more</NextContinuationToken>
<Contents><Key>x/base_1_backup_stop_sentinel.json</Key><LastModified>2026-12-27T10:00:00.000Z</LastModified></Contents>
<Contents><Key>x/base_2_backup_stop_sentinel.json</Key><LastModified>2026-12-27T12:00:00.000Z</LastModified></Contents>
<Contents><Key>x/base_3/metadata.json</Key><LastModified>2026-12-27T13:00:00.000Z</LastModified></Contents></ListBucketResult>`
	newest, next, err := newestIn([]byte(page))
	if err != nil || next != "more" || !newest.Equal(time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)) {
		t.Errorf("%s, %q, %v", newest, next, err)
	}
	if _, _, err := newestIn([]byte("<html>")); err == nil {
		t.Error("something else than a listing was accepted")
	}
}

func TestDatabaseEnv(t *testing.T) {
	proc := t.TempDir()
	add := func(name, environ string) {
		t.Helper()
		if err := errors.Join(os.Mkdir(filepath.Join(proc, name), 0o755), os.WriteFile(filepath.Join(proc, name, "environ"), []byte(environ), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	add("1", "PATH=/init\x00")
	add("self", "WALG_LIBSODIUM_KEY=wrong\x00")
	if _, err := databaseEnv(proc); err == nil {
		t.Error("found a key where there is none")
	}
	add("42", "AKUDA_BUCKET=b\x00WALG_LIBSODIUM_KEY=right\x00")
	env, err := databaseEnv(proc)
	if err != nil || !slices.Contains(env, "WALG_LIBSODIUM_KEY=right") || env[len(env)-1] != path {
		t.Errorf("%q, %v", env, err)
	}
}

func TestEndUploads(t *testing.T) {
	proc := t.TempDir()
	for name, cmdline := range map[string]string{
		"1":    "/init\x00",
		"10":   "/usr/local/bin/akuda-wal\x00push\x00pg_wal/1\x00",
		"11":   "wal-g\x00wal-push\x00pg_wal/1\x00",
		"12":   "/usr/local/bin/wal-g\x00backup-push\x00/data\x00",
		"13":   "wal-g\x00wal-fetch\x001\x00x\x00",
		"14":   "",
		"self": "wal-g\x00wal-push\x00",
	} {
		if err := errors.Join(os.Mkdir(filepath.Join(proc, name), 0o755), os.WriteFile(filepath.Join(proc, name, "cmdline"), []byte(cmdline), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	var got []int
	n, err := endUploads(proc, func(pid int) error { got = append(got, pid); return nil })
	if err != nil || n != 2 || !slices.Equal(got, []int{11, 12}) {
		t.Errorf("ended %v, %d, %v", got, n, err)
	}
}
