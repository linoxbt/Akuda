package gateway

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/linoxbt/akuda/internal/standbyfiles"
	"github.com/linoxbt/akuda/internal/store"
)

// standbyRig has the received WAL of m-standby. m-owner has none.
func standbyRig(t *testing.T) (*rig, string) {
	g := newRig(t)
	up := httptest.NewServer(g.bucket)
	t.Cleanup(up.Close)
	b, err := store.NewBucket(up.URL, "test", "key-id", secret)
	if err != nil {
		t.Fatal(err)
	}
	gw := New(g.who, b, slog.New(slog.NewJSONHandler(g.logs, nil)), NewMetrics())
	gw.received = t.TempDir()
	srv := httptest.NewServer(gw)
	t.Cleanup(srv.Close)
	g.url = srv.URL
	folder := filepath.Join(gw.received, "m-standby")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"05", "06.partial"} {
		if err := os.WriteFile(filepath.Join(folder, "0000000100000000000000"+name), []byte("wal "+name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return g, folder
}

func TestReceivedWAL(t *testing.T) {
	const five, six = "/received/000000010000000000000005", "/received/000000010000000000000006"
	g, folder := standbyRig(t)
	g.want(403, "GET", five, "") // the owner of a lineage is not the standby
	g.who.id = "m-standby"
	if got := g.want(200, "GET", five, ""); got != "wal 05" {
		t.Errorf("got %q", got)
	}
	g.want(404, "GET", six, "") // the receiver still writes to it
	g.want(403, "PUT", five, "x")
	g.want(403, "GET", "/received/stopped", "")
	resp, err := http.Get(g.url + six)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := resp.Header.Get(FirstHeader); got != "000000010000000000000005" {
		t.Errorf("first = %q", got)
	}
	if err := os.WriteFile(filepath.Join(folder, standbyfiles.Stopped), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := g.want(200, "GET", six, ""); got != "wal 06.partial" {
		t.Errorf("got %q", got)
	}
}

func TestCurrent(t *testing.T) {
	g, _ := standbyRig(t)
	record := func(current string) {
		g.bucket.mu.Lock()
		defer g.bucket.mu.Unlock()
		g.bucket.objects["/test/akuda/v1/lineages/"+linA+"/meta.json"] = `{"id":"` + linA + `","db":"db_1","owner_machine":"m-owner"}`
		if current != "" {
			g.bucket.objects["/test/akuda/v1/databases/db_1.json"] = `{"id":"db_1","name":"shop","current_lineage":"` + current + `"}`
		}
	}
	g.bucket.set(func(w http.ResponseWriter, _ *http.Request) bool { w.Header().Set("ETag", `"v1"`); return false })
	record("")
	g.want(503, "GET", "/current", "") // no answer is not "yes"
	record(linA)
	if got := g.want(200, "GET", "/current", ""); !strings.Contains(got, "true") {
		t.Errorf("got %s", got)
	}
	record(linB)
	if got := g.want(200, "GET", "/current", ""); !strings.Contains(got, "false") {
		t.Errorf("got %s", got)
	}
	g.who.id = "m-fork"
	g.want(403, "GET", "/current", "")
}
