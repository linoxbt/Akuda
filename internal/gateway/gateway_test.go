package gateway

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/linoxbt/akuda/internal/store"
	"github.com/linoxbt/akuda/internal/vx"
)

const (
	linA   = "lin_01JAAAAAAAAAAAAAAAAAAAAAAA"
	linB   = "lin_01JBBBBBBBBBBBBBBBBBBBBBBB"
	secret = "the-bucket-secret-value"
	walA   = "/test/akuda/v1/lineages/" + linA + "/walg/wal_005/000000010000000000000003.zst"
)

// fakeBucket keeps objects in memory. override can answer first. It checks how
// the gateway behaves; that real S3 servers accept its signatures is tested by
// test/local/gateway.sh.
type fakeBucket struct {
	mu       sync.Mutex
	objects  map[string]string
	requests []*http.Request
	override func(http.ResponseWriter, *http.Request) bool
}

func (b *fakeBucket) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	b.requests = append(b.requests, r)
	override := b.override
	b.mu.Unlock()
	if override != nil && override(w, r) {
		return
	}
	body, _ := io.ReadAll(r.Body)
	b.mu.Lock()
	defer b.mu.Unlock()
	old, exists := b.objects[r.URL.Path]
	switch {
	case r.Method == "PUT" && exists && r.Header.Get("If-None-Match") == "*":
		s3Error(w, 412, "PreconditionFailed")
	case r.Method == "PUT":
		b.objects[r.URL.Path] = string(body)
	case !exists:
		s3Error(w, 404, "NoSuchKey")
	default:
		io.WriteString(w, old)
	}
}

func s3Error(w http.ResponseWriter, status int, code string) {
	w.WriteHeader(status)
	fmt.Fprintf(w, "<Error><Code>%s</Code></Error>", code)
}

func (b *fakeBucket) set(f func(http.ResponseWriter, *http.Request) bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.override = f
}

func (b *fakeBucket) object(path string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.objects[path]
}

func (b *fakeBucket) last() *http.Request {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.requests[len(b.requests)-1]
}

type callers struct {
	id  string
	err error
}

func (c *callers) WhoIs(context.Context, netip.Addr) (string, error) { return c.id, c.err }

type rig struct {
	t      *testing.T
	bucket *fakeBucket
	who    *callers
	url    string
	logs   *bytes.Buffer
}

func newRig(t *testing.T) *rig {
	g := &rig{t: t, who: &callers{id: "m-owner"}, logs: &bytes.Buffer{}}
	g.bucket = &fakeBucket{objects: map[string]string{
		"/test/akuda/v1/machines/m-owner.json":           `{"machine":"m-owner","own":"` + linA + `","read":[],"read_until":null}`,
		"/test/akuda/v1/lineages/" + linA + "/meta.json": `{"id":"` + linA + `","owner_machine":"m-owner"}`,
	}}
	up := httptest.NewServer(g.bucket)
	t.Cleanup(up.Close)
	b, err := store.NewBucket(up.URL, "test", "key-id", secret)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(New(g.who, b, slog.New(slog.NewJSONHandler(g.logs, nil)), NewMetrics()))
	srv.Config.ErrorLog = nil
	t.Cleanup(srv.Close)
	g.url = srv.URL
	return g
}

func (g *rig) do(method, path, body string, header ...string) (int, string) {
	g.t.Helper()
	req, _ := http.NewRequest(method, g.url+path, strings.NewReader(body))
	for i := 0; i < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		g.t.Fatal(err)
	}
	defer resp.Body.Close()
	answer, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(answer)
}

func (g *rig) want(status int, method, path, body string, header ...string) string {
	g.t.Helper()
	got, answer := g.do(method, path, body, header...)
	if got != status {
		g.t.Fatalf("%s %s = %d %s, want %d", method, path, got, answer, status)
	}
	return answer
}

func TestOwnerWritesAndReads(t *testing.T) {
	g := newRig(t)
	g.want(200, "PUT", walA, "segment",
		"Authorization", "AWS4-HMAC-SHA256 from-the-vm", "X-Amz-Security-Token", "token",
		"X-Amz-Acl", "public-read", "If-None-Match", "something", "If-Match", "etag")
	up := g.bucket.last()
	if a := up.Header.Get("Authorization"); !strings.Contains(a, "Credential=key-id/") {
		t.Errorf("not signed with the gateway's key: %q", a)
	}
	for _, name := range []string{"X-Amz-Security-Token", "X-Amz-Acl", "If-Match"} {
		if v := up.Header.Get(name); v != "" {
			t.Errorf("%s passed on: %q", name, v)
		}
	}
	if v := up.Header.Values("If-None-Match"); len(v) != 1 || v[0] != "*" {
		t.Errorf("If-None-Match = %q, want *", v)
	}
	if got := g.want(200, "GET", walA, ""); got != "segment" {
		t.Errorf("read %q", got)
	}
}

func TestOwnerCannotOverwriteOrDelete(t *testing.T) {
	g := newRig(t)
	g.want(200, "PUT", walA, "good")
	g.want(412, "PUT", walA, "evil")
	g.want(403, "DELETE", walA, "")
	if got := g.bucket.object(walA); got != "good" {
		t.Errorf("object is now %q", got)
	}
}

func TestForkIsRefusedAndNothingReachesTheBucket(t *testing.T) {
	g := newRig(t)
	g.want(200, "PUT", walA, "parent")
	g.who.id = "m-fork" // same address, same request, another machine
	g.want(403, "PUT", strings.Replace(walA, "03.zst", "04.zst", 1), "fork")
	g.want(403, "GET", walA, "")
	g.bucket.mu.Lock()
	defer g.bucket.mu.Unlock()
	for _, r := range g.bucket.requests[3:] {
		if r.Method != "GET" || !strings.HasPrefix(r.URL.Path, "/test/akuda/v1/machines/") {
			t.Errorf("the bucket saw %s %s", r.Method, r.URL.Path)
		}
	}
}

func TestWhoAmI(t *testing.T) {
	g := newRig(t)
	if got := g.want(200, "GET", "/whoami", ""); !strings.Contains(got, `"own":"`+linA+`"`) {
		t.Error(got)
	}
	g.who.id = "m-fork"
	if got := g.want(200, "GET", "/whoami", ""); got != `{"machine":"m-fork","own":null,"read":[]}`+"\n" {
		t.Error(got)
	}
	g.who.id, g.who.err = "", vx.ErrNoSuchCaller
	g.want(403, "GET", "/whoami", "")
	g.who.err = errors.New("worker is gone")
	g.want(503, "GET", "/whoami", "")
}

// TestBrokenBucketIsNotNoRole: a fork stops archiving when it owns nothing. An
// owner must never be told that because the bucket has a problem.
func TestBrokenBucketIsNotNoRole(t *testing.T) {
	for name, answer := range map[string]func(http.ResponseWriter){
		"500":            func(w http.ResponseWriter) { s3Error(w, 500, "InternalError") },
		"403":            func(w http.ResponseWriter) { s3Error(w, 403, "AccessDenied") },
		"bucket missing": func(w http.ResponseWriter) { s3Error(w, 404, "NoSuchBucket") },
		"404, no body":   func(w http.ResponseWriter) { w.WriteHeader(404) },
		"not JSON":       func(w http.ResponseWriter) { io.WriteString(w, "{") },
		"wrong machine":  func(w http.ResponseWriter) { io.WriteString(w, `{"machine":"m-other"}`) },
	} {
		t.Run(name, func(t *testing.T) {
			g := newRig(t)
			g.bucket.set(func(w http.ResponseWriter, _ *http.Request) bool { answer(w); return true })
			g.want(503, "GET", "/whoami", "")
			g.want(503, "PUT", walA, "x")
			g.bucket.set(nil)
			g.want(200, "PUT", walA, "x") // the failure was not remembered
		})
	}
}

// TestBucketFaultsAreNotMissingObjects: a restore takes 404 for the end of the
// WAL, and a VM takes 403 for a refusal by policy.
func TestBucketFaultsAreNotMissingObjects(t *testing.T) {
	g := newRig(t)
	g.want(200, "PUT", walA, "x")
	for _, c := range []struct {
		status int
		code   string
		want   int
	}{{404, "NoSuchKey", 404}, {404, "NoSuchBucket", 502}, {404, "", 502}, {403, "SignatureDoesNotMatch", 502}, {401, "Unauthorized", 502}, {307, "Redirect", 502}, {503, "SlowDown", 503}} {
		g.bucket.set(func(w http.ResponseWriter, _ *http.Request) bool { s3Error(w, c.status, c.code); return true })
		if got, _ := g.do("GET", walA, ""); got != c.want {
			t.Errorf("bucket %d %s: gateway answered %d, want %d", c.status, c.code, got, c.want)
		}
	}
}

// TestMissingBucketDuringRestore: WAL-G asks with HEAD whether a segment exists,
// and a 404 to HEAD does not say what is missing. The lookup of the read grant,
// which comes before every read, has to notice that it is the bucket.
func TestMissingBucketDuringRestore(t *testing.T) {
	g := newRig(t)
	g.who.id = "m-restore"
	g.bucket.objects["/test/akuda/v1/machines/m-restore.json"] = `{"machine":"m-restore","own":"` + linB + `","read":["` + linA + `"],"read_until":"` +
		time.Now().Add(time.Hour).UTC().Format(time.RFC3339) + `"}`
	g.bucket.objects["/test/akuda/v1/lineages/"+linB+"/meta.json"] = `{"id":"` + linB + `","owner_machine":"m-restore"}`
	g.want(404, "HEAD", walA, "")
	g.want(200, "GET", "/whoami", "") // the machine is known as the owner of B by now
	g.bucket.set(func(w http.ResponseWriter, r *http.Request) bool { s3Error(w, 404, "NoSuchBucket"); return true })
	g.want(503, "HEAD", walA, "")
}

func TestWhatIsRemembered(t *testing.T) {
	g := newRig(t)
	recordsDown := func(w http.ResponseWriter, r *http.Request) bool {
		if strings.HasSuffix(r.URL.Path, ".json") {
			s3Error(w, 500, "InternalError")
			return true
		}
		return false
	}

	g.want(200, "PUT", walA+"1", "x")
	g.bucket.set(recordsDown)
	g.want(200, "PUT", walA+"2", "x") // ownership is remembered
	g.who.id = "m-new"                // the address went to another machine
	g.want(503, "PUT", walA+"3", "x")
	g.bucket.set(nil)
	g.want(403, "PUT", walA+"3", "x")

	// "Owns nothing" is not remembered: a new machine asks before it has a role.
	g.bucket.mu.Lock()
	g.bucket.objects["/test/akuda/v1/machines/m-new.json"] = `{"machine":"m-new","own":"` + linB + `","read":["` + linA + `"],"read_until":"` +
		time.Now().Add(time.Hour).UTC().Format(time.RFC3339) + `"}`
	g.bucket.objects["/test/akuda/v1/lineages/"+linB+"/meta.json"] = `{"id":"` + linB + `","owner_machine":"m-new"}`
	g.bucket.mu.Unlock()
	g.want(200, "PUT", strings.Replace(walA, linA, linB, 1), "x")
	g.want(200, "GET", walA+"1", "")
	g.want(403, "PUT", walA+"3", "x")

	// A read grant is not remembered either.
	g.bucket.mu.Lock()
	g.bucket.objects["/test/akuda/v1/machines/m-new.json"] = `{"machine":"m-new","own":"` + linB + `","read":["` + linA + `"],"read_until":"2020-01-01T00:00:00Z"}`
	g.bucket.mu.Unlock()
	g.want(403, "GET", walA+"1", "")
}

func TestChunkedUploadsAreRefused(t *testing.T) {
	g := newRig(t)
	g.want(501, "PUT", walA, "x", "X-Amz-Content-Sha256", "STREAMING-AWS4-HMAC-SHA256-PAYLOAD")
	g.want(501, "PUT", walA, "x", "Content-Encoding", "aws-chunked")
	if g.bucket.object(walA) != "" {
		t.Error("stored")
	}
}

// TestCutDownload: the caller must see an error, not a short object.
func TestCutDownload(t *testing.T) {
	g := newRig(t)
	g.want(200, "PUT", walA, "x")
	g.bucket.set(func(w http.ResponseWriter, _ *http.Request) bool {
		io.WriteString(w, strings.Repeat("a", 100_000)) // no length, so chunked
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	})
	resp, err := http.Get(g.url + walA)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if n, err := io.Copy(io.Discard, resp.Body); err == nil {
		t.Errorf("got %d bytes and no error", n)
	}
}

// TestUploadIsStreamed: the bucket has the first bytes before the VM has sent
// the last ones. A connection cut half way stores nothing.
func TestUploadIsStreamed(t *testing.T) {
	g := newRig(t)
	g.want(200, "GET", "/whoami", "")
	first := make(chan string, 1)
	whole := make(chan error, 1)
	g.bucket.set(func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != "PUT" {
			return false
		}
		buf := make([]byte, 5)
		io.ReadFull(r.Body, buf)
		first <- string(buf)
		_, err := io.Copy(io.Discard, r.Body)
		whole <- err
		return true
	})
	conn, err := net.Dial("tcp", strings.TrimPrefix(g.url, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	w := bufio.NewWriter(conn)
	fmt.Fprintf(w, "PUT %s HTTP/1.1\r\nHost: x\r\nContent-Length: 1000000\r\n\r\nfirst", walA)
	w.Flush()
	select {
	case got := <-first:
		if got != "first" {
			t.Errorf("got %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nothing reached the bucket: the upload is held back")
	}
	conn.Close()
	select {
	case err := <-whole:
		if err == nil {
			t.Error("a cut upload looked whole to the bucket")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the bucket never saw the cut")
	}
}

func TestLogHasNoCredentials(t *testing.T) {
	g := newRig(t)
	g.want(200, "PUT", walA, "x", "Authorization", "from-the-vm")
	g.who.id = "m-fork"
	g.want(403, "PUT", walA, "x", "Authorization", "from-the-vm")
	g.bucket.set(func(w http.ResponseWriter, _ *http.Request) bool { panic(http.ErrAbortHandler) })
	g.want(503, "PUT", walA, "x")
	time.Sleep(50 * time.Millisecond)
	logs := g.logs.String()
	for _, bad := range []string{secret, "key-id", "from-the-vm", "Signature"} {
		if strings.Contains(logs, bad) {
			t.Errorf("the log holds %q", bad)
		}
	}
	if !strings.Contains(logs, `"machine":"m-fork"`) || !strings.Contains(logs, `"decision":"refuse"`) {
		t.Errorf("the refusal is not in the log:\n%s", logs)
	}
}

type copies struct {
	bucket *store.Bucket
	keys   []string
}

func (c *copies) Add(key string)        { c.keys = append(c.keys, key) }
func (c *copies) Bucket() *store.Bucket { return c.bucket }

// WAL-G must hear the same from a locked bucket as from another one.
func TestLockedObjectReadsAsExisting(t *testing.T) {
	g := newRig(t)
	g.bucket.set(func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodPut {
			return false
		}
		s3Error(w, http.StatusConflict, "ObjectLockedByBucketPolicy")
		return true
	})
	answer := g.want(http.StatusPreconditionFailed, "PUT", "/test/akuda/v1/lineages/"+linA+"/walg/wal_005/x", "data")
	if !strings.Contains(answer, "PreconditionFailed") {
		t.Error(answer)
	}
}

func TestReadsFromTheSecondBucket(t *testing.T) {
	const key = "/test/akuda/v1/lineages/" + linA + "/walg/wal_005/x"
	record := `{"machine":"m-new","own":null,"read":["` + linA + `"],"read_until":"2099-01-01T00:00:00Z","read_from":"copy"}`
	g := newRig(t)
	g.who.id = "m-new"
	g.bucket.objects["/test/akuda/v1/machines/m-new.json"] = record
	g.bucket.objects[key] = "first"
	// Without a second bucket: not the first one, and not "no such object".
	g.want(http.StatusServiceUnavailable, "GET", key, "")

	second := &fakeBucket{objects: map[string]string{"/two" + strings.TrimPrefix(key, "/test"): "second"}}
	up := httptest.NewServer(second)
	t.Cleanup(up.Close)
	b, err := store.NewBucket(up.URL, "two", "key-2", secret)
	if err != nil {
		t.Fatal(err)
	}
	c := &copies{bucket: b}
	first := httptest.NewServer(g.bucket)
	t.Cleanup(first.Close)
	one, _ := store.NewBucket(first.URL, "test", "key-id", secret)
	srv := httptest.NewServer(New(g.who, one, slog.New(slog.NewJSONHandler(g.logs, nil)), NewMetrics()).WithCopies(c))
	t.Cleanup(srv.Close)
	g.url = srv.URL
	if got := g.want(http.StatusOK, "GET", key, ""); got != "second" {
		t.Errorf("read %q", got)
	}
	g.want(http.StatusForbidden, "PUT", key, "data")

	g.who.id = "m-owner"
	if got := g.want(http.StatusOK, "GET", key, ""); got != "first" {
		t.Errorf("the owner read %q", got)
	}
	g.want(http.StatusOK, "PUT", key+"new", "data")
	if len(c.keys) != 1 || c.keys[0] != strings.TrimPrefix(key, "/test/")+"new" {
		t.Errorf("to be copied: %v", c.keys)
	}
}
