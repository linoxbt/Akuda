package mirror

import (
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/linoxbt/akuda/internal/store"
)

type memory struct {
	mu      sync.Mutex
	objects map[string]string
	order   []string // keys, as they were written
	down    bool
}

func (b *memory) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	key := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/b"), "/")
	body, there := b.objects[key]
	fail := func(status int, code string) {
		w.WriteHeader(status)
		fmt.Fprintf(w, "<Error><Code>%s</Code></Error>", code)
	}
	switch {
	case b.down:
		fail(500, "InternalError")
	case key == "":
		type content struct {
			Key          string
			Size         int
			LastModified time.Time
		}
		var page struct {
			XMLName  xml.Name `xml:"ListBucketResult"`
			Contents []content
		}
		for k, v := range b.objects {
			if strings.HasPrefix(k, r.URL.Query().Get("prefix")) {
				page.Contents = append(page.Contents, content{k, len(v), time.Unix(int64(len(v)), 0)})
			}
		}
		xml.NewEncoder(w).Encode(page)
	case r.Method == http.MethodGet && !there:
		fail(404, "NoSuchKey")
	case r.Method == http.MethodGet:
		w.Header().Set("ETag", fmt.Sprintf(`"%x"`, md5.Sum([]byte(body))))
		w.Header().Set("Content-Length", fmt.Sprint(len(body)))
		io.WriteString(w, body)
	case r.Method == http.MethodPut && r.Header.Get("If-None-Match") == "*" && there:
		fail(409, store.LockedCode)
	case r.Method == http.MethodPut:
		raw, _ := io.ReadAll(r.Body)
		sum := md5.Sum(raw)
		if want := r.Header.Get("Content-Md5"); want != "" && want != base64.StdEncoding.EncodeToString(sum[:]) {
			fail(400, "BadDigest")
			return
		}
		b.objects[key] = string(raw)
		b.order = append(b.order, key)
	default:
		fail(400, "a mirror does not do this: "+r.Method)
	}
}

const lin = lineages + "lin_01AAAAAAAAAAAAAAAAAAAAAAAA/"

func setup(t *testing.T, objects map[string]string) (m *Mirror, to *memory) {
	open := func(b *memory) *store.Bucket {
		s := httptest.NewServer(b)
		t.Cleanup(s.Close)
		bucket, err := store.NewBucket(s.URL, "b", "id", "secret")
		if err != nil {
			t.Fatal(err)
		}
		return bucket
	}
	to = &memory{objects: map[string]string{}}
	return New(open(&memory{objects: objects}), open(to), slog.New(slog.NewTextHandler(io.Discard, nil))), to
}

func TestABackupIsWholeBeforeItLooksWhole(t *testing.T) {
	const base = lin + "walg/basebackups_005/base_1"
	m, to := setup(t, map[string]string{base + sentinel: "{}", base + "/a": "a", base + "/b": "b", base + "/c": "c", lin + "meta.json": "{}"})
	m.Add(base + sentinel) // before anything else of it
	if m.Drain(context.Background()) {
		t.Error("something is left")
	}
	if at := slices.Index(to.order, base+sentinel); at < 0 || !slices.Contains(to.order[:at], base+"/a") || !slices.Contains(to.order[:at], base+"/b") || !slices.Contains(to.order[:at], base+"/c") {
		t.Errorf("copied as %v", to.order)
	}
	if _, ok := to.objects[lin+"meta.json"]; !ok {
		t.Error("the lineage's record is missing")
	}
}

func TestCompareFindsWhatWasForgotten(t *testing.T) {
	m, to := setup(t, map[string]string{lin + "walg/wal_005/1": "one", lin + "walg/wal_005/2": "two"})
	to.objects[lin+"walg/wal_005/1"] = "was here"
	to.objects[lin+"walg/wal_005/0"] = "pruned in the first"
	if err := m.Compare(context.Background()); err != nil {
		t.Fatal(err)
	}
	m.Drain(context.Background())
	if to.objects[lin+"walg/wal_005/2"] != "two" || to.objects[lin+"walg/wal_005/1"] != "was here" || to.objects[lin+"walg/wal_005/0"] == "" {
		t.Errorf("%v", to.objects)
	}
	if _, failed := m.Done(); failed != 1 {
		t.Errorf("%d failures, want 1 for the object that differs", failed)
	}
}

func TestABucketThatIsAway(t *testing.T) {
	m, to := setup(t, map[string]string{lin + "walg/wal_005/1": "one", lin + "meta.json": "{}"})
	to.down = true
	m.Add(lin + "walg/wal_005/1")
	if !m.Drain(context.Background()) || m.Waiting() != 2 {
		t.Errorf("%d wait, want 2", m.Waiting())
	}
	to.down = false
	if m.Drain(context.Background()) || m.Waiting() != 0 || to.objects[lin+"walg/wal_005/1"] != "one" {
		t.Errorf("%d wait, and the copy has %v", m.Waiting(), to.objects)
	}
}

func TestRecordsAreCopiedAgainWhenTheyChange(t *testing.T) {
	const db, owner, fork = databases + "db_1.json", machines + "mch_1.json", machines + "mch_2.json"
	from := map[string]string{db: `{"history":[{"lineage":"lin_1"}]}`, lineages + "lin_1/current.json": "{}", lineages + "lin_1/meta.json": "{}", owner: `{"own":"lin_1"}`, fork: `{"own":null}`}
	m, to := setup(t, from)
	for _, now := range []string{from[db], `{"history":[{"lineage":"lin_1"}], "changed": 1}`} {
		from[db] = now
		if err := m.Records(context.Background()); err != nil {
			t.Fatal(err)
		}
		m.Drain(context.Background())
		if to.objects[db] != now {
			t.Errorf("the copy has %s", to.objects[db])
		}
	}
	if to.objects[lineages+"lin_1/current.json"] == "" || to.objects[owner] == "" || to.objects[fork] != "" {
		t.Errorf("%v", to.objects)
	}
}
