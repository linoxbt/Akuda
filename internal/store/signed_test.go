package store

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// memory is a bucket with what these tests need of S3.
type memory struct {
	sync.Mutex
	objects map[string]string
	version map[string]int
}

func (m *memory) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.Lock()
	defer m.Unlock()
	key := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/test"), "/")
	q := r.URL.Query()
	old, there := m.objects[key]
	etag := fmt.Sprintf(`"v%d"`, m.version[key])
	switch {
	case r.Method == "GET" && q.Has("list-type"):
		folders, keys := map[string]bool{}, []string{}
		for k := range m.objects {
			if rest, ok := strings.CutPrefix(k, q.Get("prefix")); ok {
				if i := strings.Index(rest, "/"); i >= 0 && q.Get("delimiter") == "/" {
					folders[q.Get("prefix")+rest[:i+1]] = true
				} else {
					keys = append(keys, k)
				}
			}
		}
		slices.Sort(keys)
		fmt.Fprint(w, "<ListBucketResult>")
		for _, k := range keys {
			fmt.Fprintf(w, "<Contents><Key>%s</Key><LastModified>2026-12-30T00:00:00Z</LastModified></Contents>", k)
		}
		for f := range folders {
			fmt.Fprintf(w, "<CommonPrefixes><Prefix>%s</Prefix></CommonPrefixes>", f)
		}
		fmt.Fprint(w, "</ListBucketResult>")
	case r.Method == "PUT":
		if (r.Header.Get("If-None-Match") == "*" && there) || (r.Header.Get("If-Match") != "" && r.Header.Get("If-Match") != etag) {
			w.WriteHeader(412)
			fmt.Fprint(w, "<Error><Code>PreconditionFailed</Code></Error>")
			return
		}
		body, _ := io.ReadAll(r.Body)
		m.objects[key] = string(body)
		m.version[key]++
	case !there:
		w.WriteHeader(404)
		fmt.Fprint(w, "<Error><Code>NoSuchKey</Code></Error>")
	default:
		w.Header().Set("ETag", etag)
		io.WriteString(w, old)
	}
}

func TestZeroLossIsKeptAndNotBelievedInAChangedRecord(t *testing.T) {
	ctx := context.Background()
	m := &memory{objects: map[string]string{}, version: map[string]int{}}
	srv := httptest.NewServer(m)
	defer srv.Close()
	b, err := NewBucket(srv.URL, "test", "id", "secret")
	if err != nil {
		t.Fatal(err)
	}
	signer, err := NewSigner(strings.Repeat("ab", 32))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	lin := NewLineageID(now)
	db := Database{ID: "db_1", Name: "shop", PGMajor: 17, CPUs: 1, Memory: "1G", DataDisk: "10G", CurrentLineage: lin, History: []Tenure{{lin, now}}}
	if err := b.CreateLineage(ctx, Lineage{ID: lin, DB: db.ID, OwnerMachine: "m-1", Reason: "create", CreatedAt: now}, signer); err != nil {
		t.Fatal(err)
	}
	if err := b.CreateDatabase(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err := b.SignHistory(ctx, db, signer); err != nil {
		t.Fatal(err)
	}
	load := func() (Database, []string) {
		t.Helper()
		d, version, notes, err := b.LoadDatabase(ctx, db.ID, signer)
		if err != nil {
			t.Fatal(err)
		}
		db.ZeroLoss = lin
		if err := b.ReplaceDatabase(ctx, db, version); err != nil {
			t.Fatal(err)
		}
		return d, notes
	}
	if d, notes := load(); d.ZeroLoss != "" || len(notes) != 0 {
		t.Errorf("before: %q, %v", d.ZeroLoss, notes)
	}
	if d, notes := load(); d.ZeroLoss != lin || len(notes) != 0 {
		t.Errorf("after: %q, %v", d.ZeroLoss, notes)
	}
	db.CPUs = 2
	load()
	if d, notes := load(); d.ZeroLoss != "" || len(notes) != 1 {
		t.Errorf("a changed record was believed: %q, %v", d.ZeroLoss, notes)
	}
}
