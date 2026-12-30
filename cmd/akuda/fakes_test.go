package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/md5"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// These tests run the real akuda program. Around it are a vx command and a bucket
// that only pretend, so they show what akuda decides and says, and nothing about
// virtax or R2. test/ has the tests on the real ones.

var program string // the akuda under test

func TestMain(m *testing.M) {
	if os.Getenv("FAKE_VX") != "" {
		os.Exit(fakeVX(os.Getenv("FAKE_VX"), os.Args[1:]))
	}
	flag.Parse()
	flag.Set("test.parallel", "24") // they mostly wait, so more than one for each CPU
	dir, err := os.MkdirTemp("", "akuda-cli")
	if err != nil {
		panic(err)
	}
	program = filepath.Join(dir, "akuda")
	if out, err := exec.Command("go", "build", "-o", program, ".").CombinedOutput(); err != nil {
		panic(string(out))
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// world is the state behind the fake vx. Every call reads and writes the file.
type world struct {
	Next     int
	Machines map[string]*fakeMachine
	Ports    []*fakePort
	Calls    []string

	// What goes wrong, if anything.
	VerifyLost  bool   // virtax goes away while the restored database is checked
	NotReached  bool   // recovery ends before the target
	IgnoreAllow bool   // a change of who may call a port has no effect
	StopLSN     string // where a machine's Postgres writes its last checkpoint, "" for an unclean end
	NoCert      bool   // Postgres does not take a certificate
	Revive      bool   // whatever stopped runs again once a restore has been verified
}

type fakeMachine struct {
	Name, Phase string
	Labels      map[string]string
	Cert        string // of its Postgres, in base64
}

type fakePort struct {
	ID      string            `json:"id"`
	Address string            `json:"address"`
	Port    int               `json:"port"`
	From    []string          `json:"from"`
	Labels  map[string]string `json:"labels"`
	To      map[string]string `json:"to"`
}

func change(file string, f func(w *world) int) int {
	lock, err := os.Create(file + ".lock")
	if err != nil {
		panic(err)
	}
	defer lock.Close()
	syscall.Flock(int(lock.Fd()), syscall.LOCK_EX)
	var w world
	raw, err := os.ReadFile(file)
	if err == nil {
		err = json.Unmarshal(raw, &w)
	}
	if err != nil {
		panic(err)
	}
	code := f(&w)
	raw, _ = json.Marshal(w)
	// Whole or not at all, because this process can be killed at any moment.
	err = os.WriteFile(file+".new", raw, 0o600)
	if err == nil {
		err = os.Rename(file+".new", file)
	}
	if err != nil {
		panic(err)
	}
	return code
}

func values(args []string, flag string) (found []string) {
	for i, a := range args {
		if a == "--" {
			break
		}
		if a == flag && i+1 < len(args) {
			found = append(found, args[i+1])
		}
	}
	return found
}

func labels(args []string) map[string]string {
	all := map[string]string{}
	for _, l := range values(args, "--label") {
		k, v, _ := strings.Cut(l, "=")
		all[k] = v
	}
	return all
}

func fakeVX(file string, args []string) int {
	if len(args) > 1 && args[1] == "--json" {
		args = slices.Delete(slices.Clone(args), 1, 2)
	}
	line := strings.Join(args, " ")
	is := func(prefix string) bool { return strings.HasPrefix(line+" ", prefix+" ") }
	if is("machine logs") { // until the machine has stopped
		for {
			text, end := "", false
			change(file, func(w *world) int {
				m := w.Machines[args[2]]
				if end = m == nil || m.Phase != "running"; end {
					switch {
					case w.NotReached && strings.HasPrefix(m.Name, "new"):
						text = "FATAL:  recovery ended before configured recovery target was reached\n"
					case w.StopLSN != "":
						text = "LOG:  checkpoint complete: wrote 3 buffers; lsn=" + w.StopLSN + ", redo lsn=" + w.StopLSN + "\nLOG:  database system is shut down\n"
					}
				}
				return 0
			})
			fmt.Print(text)
			if end {
				return 0
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	return change(file, func(w *world) int {
		w.Calls = append(w.Calls, line)
		answer := func(v any) int { json.NewEncoder(os.Stdout).Encode(v); return 0 }
		create := func(kind string) int {
			w.Next++
			return answer(map[string]string{"id": fmt.Sprintf("%s_%d", kind, w.Next)})
		}
		no := func(code int, text string) int { fmt.Fprintln(os.Stderr, text); return code }
		port := func(id string) *fakePort {
			for _, p := range w.Ports {
				if p.ID == id {
					return p
				}
			}
			return nil
		}
		exec := func(output string, code int) int {
			answer(map[string][]byte{"output": []byte(output)})
			return answer(map[string]any{"exited": map[string]int{"code": code}})
		}
		switch {
		case is("machine list"):
			list := []any{}
			for id, m := range w.Machines {
				list = append(list, map[string]any{"id": id, "name": m.Name, "labels": m.Labels})
			}
			return answer(map[string]any{"machines": list})
		case is("port list"):
			return answer(map[string]any{"ports": append([]*fakePort{}, w.Ports...)})
		case is("secret store list"), is("network list"), is("disk list"), is("point list"):
			return answer(map[string]any{"things": []any{}})
		case is("secret store create"), is("network create"), is("disk copy"), is("disk create"), is("machine capture"):
			return create("thing")
		case is("point get"):
			return answer(map[string]any{"disks": []map[string]string{{"name": "boot", "disk": "d1"}, {"name": "data", "disk": "d2"}}})
		case is("machine create"):
			w.Next++
			id := fmt.Sprintf("mch_new%d", w.Next)
			w.Machines[id] = &fakeMachine{Name: values(args, "--name")[0], Phase: "running", Labels: labels(args)}
			return answer(map[string]string{"id": id})
		case is("machine get"):
			m := w.Machines[args[2]]
			if m == nil {
				return no(3, "no such machine")
			}
			return answer(map[string]any{"phase": m.Phase, "ended": nil})
		case is("machine stop"), is("machine start"):
			m := w.Machines[args[2]]
			if m == nil {
				return no(3, "no such machine")
			}
			m.Phase = map[string]string{"stop": "stopped", "start": "running"}[args[1]]
			return 0
		case is("machine remove"):
			delete(w.Machines, args[2])
			return 0
		case is("machine call"):
			if strings.HasSuffix(line, "/BackupNow") {
				return answer(map[string]any{"id": 1, "running": false, "started": time.Now(), "finished": time.Now()})
			}
			return answer(map[string]any{})
		case is("machine exec"):
			m := w.Machines[args[2]]
			switch {
			case m == nil || m.Phase != "running":
				return no(7, "the machine does not run")
			case strings.Contains(line, "pg_is_in_recovery") && w.NotReached:
				m.Phase = "stopped"
				return no(7, "the machine has stopped")
			case strings.Contains(line, "pg_is_in_recovery"):
				return exec("f\n", 0)
			case strings.Contains(line, "akuda-verify") && w.VerifyLost:
				return no(7, "virtax does not answer")
			case strings.Contains(line, "akuda-verify"):
				if w.Revive {
					for _, m := range w.Machines {
						m.Phase = "running"
					}
				}
				return exec(`{"recovery_ended":true,"last_commit":null,"replayed_to":"0/6000000"}`+"\n", 0)
			case strings.Contains(line, "akuda-wal tls-request"):
				key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
				der, _ := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
				return exec(string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})), 0)
			case strings.Contains(line, "akuda-wal tls-install"):
				if w.NoCert {
					return exec("Postgres does not use the new certificate\n", 1)
				}
				m.Cert = args[len(args)-1]
				return exec("", 0)
			case strings.Contains(line, "show archive_command"):
				return exec("/bin/true\n", 0)
			}
			return exec("1\n", 0)
		case is("port allocate"):
			w.Next++
			var to map[string]string
			if v := values(args, "--to"); len(v) > 0 {
				machine, _, _ := strings.Cut(v[0], ":")
				to = map[string]string{"machine": machine}
			}
			w.Ports = append(w.Ports, &fakePort{ID: fmt.Sprintf("prt_%d", w.Next), Address: "192.0.2.1", Port: 30001,
				From: append([]string{}, values(args, "--from")...), Labels: labels(args), To: to})
			return 0
		case is("port allow"):
			if p := port(args[2]); p != nil && !w.IgnoreAllow {
				p.From = append([]string{}, values(args, "--from")...)
			}
			return 0
		case is("port route"):
			machine, _, _ := strings.Cut(values(args, "--to")[0], ":")
			port(args[2]).To = map[string]string{"machine": machine}
			return 0
		}
		return 0 // the waits, and what no test looks at
	})
}

// fakeBucket keeps objects in memory and knows the conditions of a PUT.
type fakeBucket struct {
	mu      sync.Mutex
	objects map[string]fakeObject
	locked  bool // nothing under lineages/ can be deleted
	// put is asked before a PUT is done. It can answer in its place.
	put func(b *fakeBucket, w http.ResponseWriter, key string, body []byte) (answered bool)
	get func(w http.ResponseWriter, key string) (answered bool)
}

func (b *fakeBucket) lock(on bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.locked = on
}

func (b *fakeBucket) size() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.objects)
}

func (b *fakeBucket) onPut(f func(b *fakeBucket, w http.ResponseWriter, key string, body []byte) bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.put = f
}

func (b *fakeBucket) onGet(f func(w http.ResponseWriter, key string) bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.get = f
}

type fakeObject struct {
	body []byte
	at   time.Time
}

func etag(body []byte) string { return fmt.Sprintf(`"%x"`, md5.Sum(body)) }

func (b *fakeBucket) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	key := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/bucket"), "/")
	o, there := b.objects[key]
	fail := func(status int, code string) {
		w.WriteHeader(status)
		fmt.Fprintf(w, "<Error><Code>%s</Code></Error>", code)
	}
	switch {
	case r.Method == http.MethodGet && key == "":
		type content struct {
			Key          string
			Size         int
			LastModified time.Time
		}
		var page struct {
			XMLName        xml.Name `xml:"ListBucketResult"`
			Contents       []content
			CommonPrefixes []struct{ Prefix string }
		}
		prefix, folders := r.URL.Query().Get("prefix"), map[string]bool{}
		for k, o := range b.objects {
			rest, ok := strings.CutPrefix(k, prefix)
			if folder, _, deeper := strings.Cut(rest, "/"); ok && deeper && r.URL.Query().Get("delimiter") == "/" {
				folders[prefix+folder+"/"] = true
			} else if ok {
				page.Contents = append(page.Contents, content{k, len(o.body), o.at})
			}
		}
		for f := range folders {
			page.CommonPrefixes = append(page.CommonPrefixes, struct{ Prefix string }{f})
		}
		slices.SortFunc(page.Contents, func(x, y content) int { return strings.Compare(x.Key, y.Key) })
		xml.NewEncoder(w).Encode(page)
	case r.Method == http.MethodGet && b.get != nil && b.get(w, key):
	case r.Method == http.MethodGet && !there:
		fail(404, "NoSuchKey")
	case r.Method == http.MethodGet:
		w.Header().Set("ETag", etag(o.body))
		w.Write(o.body)
	case r.Method == http.MethodDelete && b.locked && strings.HasPrefix(key, "akuda/v1/lineages/"):
		fail(409, "ObjectLockedByBucketPolicy")
	case r.Method == http.MethodDelete:
		delete(b.objects, key)
		w.WriteHeader(204)
	case r.Method == http.MethodPut:
		body, _ := io.ReadAll(r.Body)
		if r.Header.Get("If-None-Match") == "*" && there || r.Header.Get("If-Match") != "" && (!there || etag(o.body) != r.Header.Get("If-Match")) {
			fail(412, "PreconditionFailed")
			return
		}
		if b.put != nil && b.put(b, w, key, body) {
			return
		}
		b.objects[key] = fakeObject{body, time.Now()}
	}
}

const (
	shopID  = "db_01SHOP"
	oldLin  = "lin_01AAAAAAAAAAAAAAAAAAAAAAAA"
	ownerID = "mch_owner"
	record  = "akuda/v1/databases/" + shopID + ".json"
	onlyMe  = "203.0.113.7/32"
)

type rig struct {
	t      *testing.T
	dir    string
	bucket *fakeBucket
	env    []string
}

// newRig has a database "shop" with a backup and three more WAL segments. Its machine
// runs, and its port lets in onlyMe.
func newRig(t *testing.T) *rig {
	r := &rig{t: t, dir: t.TempDir(), bucket: &fakeBucket{objects: map[string]fakeObject{}}}
	server := httptest.NewServer(r.bucket)
	t.Cleanup(server.Close)
	start := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	put := func(key string, at time.Time, value any) {
		raw, _ := json.Marshal(value)
		r.bucket.objects[key] = fakeObject{raw, at}
	}
	put(record, start, map[string]any{"id": shopID, "name": "shop", "pg_major": 17, "cpus": 1, "memory": "1G", "data_disk": "5G",
		"current_lineage": oldLin, "history": []any{map[string]any{"lineage": oldLin, "from": start}}})
	root := "akuda/v1/lineages/" + oldLin + "/"
	put(root+"meta.json", start, map[string]any{"id": oldLin, "db": shopID, "owner_machine": ownerID, "reason": "create", "created_at": start})
	const first = "000000010000000000000002"
	put(root+"walg/basebackups_005/base_"+first+"_backup_stop_sentinel.json", start.Add(time.Minute),
		map[string]any{"StartWalFileName": first, "EndWalFileName": first, "FinishTime": start.Add(time.Minute)})
	for i := 2; i <= 5; i++ {
		put(fmt.Sprintf("%swalg/wal_005/0000000100000000%08X.zst", root, i), start.Add(time.Duration(i)*time.Minute), "wal")
	}

	r.file("kit.json", fmt.Sprintf(`{"id":%q,"name":"shop","key":%q}`, shopID, strings.Repeat("a1", 32)))
	raw, _ := json.Marshal(world{StopLSN: "0/6000028", Machines: map[string]*fakeMachine{ownerID: {Name: "shop", Phase: "running"}},
		Ports: []*fakePort{{ID: "prt_shop", Address: "192.0.2.1", Port: 30000, From: []string{onlyMe}, Labels: map[string]string{"akuda-db": shopID}, To: map[string]string{"machine": ownerID}}}})
	r.file("world", string(raw))
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	r.file("bin/vx", "#!/bin/sh\nFAKE_VX='"+r.path("world")+"' exec '"+self+"' \"$@\"\n")
	r.env = append(os.Environ(), "PATH="+r.path("bin")+":"+os.Getenv("PATH"), "XDG_STATE_HOME="+r.path("state"), "AKUDA_PUBLIC_ADDRESS=",
		"R2_ENDPOINT="+server.URL, "R2_BUCKET=bucket", "R2_KEY_ID=id", "R2_SECRET=secret", "AKUDA_GATEWAY=http://gateway", "AKUDA_PG_DISK=disk")
	return r
}

func (r *rig) path(name string) string { return filepath.Join(r.dir, name) }

func (r *rig) file(name, text string) {
	os.MkdirAll(filepath.Dir(r.path(name)), 0o700)
	if err := os.WriteFile(r.path(name), []byte(text), 0o700); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) world(f func(w *world)) {
	change(r.path("world"), func(w *world) int { f(w); return 0 })
}

func (r *rig) stopped() { r.world(func(w *world) { w.Machines[ownerID].Phase = "stopped" }) }

// akuda runs the program and returns its exit code and both outputs.
func (r *rig) akuda(args ...string) (code int, stdout, stderr string) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, args...)
	var out, message bytes.Buffer
	cmd.Env, cmd.Dir, cmd.Stdout, cmd.Stderr = r.env, r.dir, &out, &message
	err := cmd.Run()
	if exit := (*exec.ExitError)(nil); err != nil && !errors.As(err, &exit) {
		r.t.Fatal(err)
	}
	return cmd.ProcessState.ExitCode(), out.String(), message.String()
}

func (r *rig) restore(args ...string) (int, string, string) {
	return r.akuda(append([]string{"restore", "shop", "--kit", r.path("kit.json"), "--name", "new"}, args...)...)
}

func (r *rig) current() string {
	r.bucket.mu.Lock()
	defer r.bucket.mu.Unlock()
	var d struct {
		Current string `json:"current_lineage"`
	}
	json.Unmarshal(r.bucket.objects[record].body, &d)
	return d.Current
}

// want reports each text that is missing.
func want(t *testing.T, where, text string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(text, p) {
			t.Errorf("%s does not say %q:\n%s", where, p, text)
		}
	}
}
