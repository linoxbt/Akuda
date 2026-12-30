// Package gateway is the S3 proxy between database machines and the bucket. It
// is the only part of Akuda that holds the bucket keys.
package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/linoxbt/akuda/internal/policy"
	"github.com/linoxbt/akuda/internal/standbyfiles"
	"github.com/linoxbt/akuda/internal/store"
	"github.com/linoxbt/akuda/internal/vx"
)

const lookupTimeout = 15 * time.Second

// Gateway is an http.Handler.
type Gateway struct {
	callers vx.Callers
	bucket  *store.Bucket
	copies  Copies // nil if there is no second bucket
	// received has a folder for each standby on this server, by its machine's ID.
	received string
	log      *slog.Logger
	metrics  *Metrics

	// owned maps a machine ID to the lineage it owns. Ownership is never
	// changed or taken away, so an entry cannot go stale. Nothing else is kept:
	// not addresses, not read grants, and not "owns nothing".
	owned sync.Map
}

// Copies is the second bucket.
type Copies interface {
	// Add says that the first bucket has a new object.
	Add(key string)
	// Bucket is where the copies are.
	Bucket() *store.Bucket
}

// WithCopies makes the gateway tell c of every upload, and lets machines read from
// it if their record says so.
func (g *Gateway) WithCopies(c Copies) *Gateway { g.copies = c; return g }

func New(callers vx.Callers, bucket *store.Bucket, log *slog.Logger, metrics *Metrics) *Gateway {
	return &Gateway{callers: callers, bucket: bucket, log: log, metrics: metrics, received: standbyfiles.Received}
}

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	e := &entry{start: time.Now(), method: r.Method, remote: r.RemoteAddr}
	defer func() {
		e.finish(g) // before the panic goes on: an aborted transfer is logged too
		if p := recover(); p != nil {
			panic(p)
		}
	}()

	facts := g.identify(r)
	e.machine = facts.MachineID

	req, err := policy.Classify(r.Method, r.URL.EscapedPath(), r.URL.RawQuery, r.Header, g.bucket.Name())
	e.action, e.lineage, e.key = req.Action, req.Lineage, req.Key
	if err != nil {
		e.decision = policy.Decision{Status: http.StatusForbidden, Role: policy.RoleNone, Reason: err.Error()}
		e.key = ""
		g.fail(w, e, e.decision.Status, "AccessDenied", err.Error())
		return
	}

	if facts.LookupErr == nil && facts.MachineID != "" {
		facts = g.lookUp(r.Context(), facts.MachineID, req)
	}
	if facts.LookupErr != nil {
		e.err = facts.LookupErr
	}

	now := time.Now()
	e.decision = policy.Decide(facts, req, now)
	switch {
	case !e.decision.Allow && e.decision.Status == http.StatusServiceUnavailable:
		g.fail(w, e, e.decision.Status, "ServiceUnavailable", e.decision.Reason)
	case !e.decision.Allow:
		g.fail(w, e, http.StatusForbidden, "AccessDenied", e.decision.Reason)
	case req.Action == policy.ActionWhoAmI:
		g.whoAmI(w, e, facts, now)
	case req.Action == policy.ActionCurrent:
		g.current(w, r, e, facts.OwnedLineage())
	case req.Action == policy.ActionGetReceived:
		g.getReceived(w, e, facts.MachineID, req.Key)
	default:
		g.forward(w, r, e, req)
	}
}

// identify asks virtax who calls. It does so for every request.
func (g *Gateway) identify(r *http.Request) policy.Facts {
	from, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return policy.Facts{LookupErr: err}
	}
	ctx, cancel := context.WithTimeout(r.Context(), lookupTimeout)
	defer cancel()
	id, err := g.callers.WhoIs(ctx, from.Addr().Unmap())
	if errors.Is(err, vx.ErrNoSuchCaller) {
		return policy.Facts{}
	}
	if err != nil {
		return policy.Facts{LookupErr: err}
	}
	return policy.Facts{MachineID: id}
}

// lookUp reads the records that decide what a machine may do.
func (g *Gateway) lookUp(ctx context.Context, id string, req policy.Request) policy.Facts {
	if own, ok := g.owned.Load(id); ok && req.Lineage == own.(string) {
		return policy.Facts{
			MachineID: id,
			Machine:   &policy.Machine{ID: id, Own: own.(string)},
			Own:       &policy.Lineage{ID: own.(string), OwnerMachine: id},
		}
	}

	facts := policy.Facts{MachineID: id}
	if req.Action == policy.ActionGetReceived { // no record in the bucket says anything about it
		facts.Received, facts.LookupErr = isFolder(filepath.Join(g.received, id))
		return facts
	}
	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	m, err := g.bucket.GetMachine(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return facts
	}
	if err != nil {
		facts.LookupErr = err
		return facts
	}
	facts.Machine = &policy.Machine{ID: m.Machine, Read: m.Read, FromCopy: m.ReadFrom == store.FromCopy}
	if m.ReadUntil != nil {
		facts.Machine.ReadUntil = *m.ReadUntil
	}
	if m.Own == nil || *m.Own == "" {
		return facts
	}

	facts.Machine.Own = *m.Own
	l, err := g.bucket.GetLineage(ctx, *m.Own)
	if errors.Is(err, store.ErrNotFound) {
		return facts
	}
	if err != nil {
		facts.LookupErr = err
		return facts
	}
	facts.Own = &policy.Lineage{ID: l.ID, OwnerMachine: l.OwnerMachine}
	if own := facts.OwnedLineage(); own != "" {
		g.owned.Store(id, own)
	}
	return facts
}

// Identity is the answer to GET /whoami.
type Identity struct {
	Machine string   `json:"machine"`
	Own     *string  `json:"own"`
	Read    []string `json:"read"` // grants that are valid now
	// Registered means that the machine has a record. Without Own it is then a
	// fork or a drill, and not a machine whose record is still to come.
	Registered bool `json:"registered,omitempty"`
}

func (g *Gateway) whoAmI(w http.ResponseWriter, e *entry, f policy.Facts, now time.Time) {
	answer := Identity{Machine: f.MachineID, Read: []string{}}
	if own := f.OwnedLineage(); own != "" {
		answer.Own = &own
	}
	if f.Machine != nil {
		answer.Registered = true
		for _, lineage := range f.Machine.Read {
			if f.RoleIn(lineage, now) == policy.RoleReader {
				answer.Read = append(answer.Read, lineage)
			}
		}
	}
	body, _ := json.Marshal(answer)
	w.Header().Set("Content-Type", "application/json")
	e.status = http.StatusOK
	w.WriteHeader(e.status)
	n, _ := w.Write(append(body, '\n'))
	e.out = int64(n)
}

var (
	sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)

	// Only these headers pass. The caller's Authorization and
	// x-amz-security-token are therefore dropped, and so is any header that
	// would change what an operation does, such as x-amz-acl.
	readHeaders  = []string{"Range", "If-Match", "If-None-Match", "If-Modified-Since", "If-Unmodified-Since"}
	writeHeaders = []string{"Content-Type", "Content-Md5"}
	replyHeaders = []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "Etag", "Last-Modified"}
)

const checksumPrefix = "X-Amz-Checksum-"

func copyHeaders(to, from http.Header, names []string) {
	for _, name := range names {
		if v := from.Values(name); len(v) > 0 {
			to[name] = v
		}
	}
	for name, v := range from {
		if strings.HasPrefix(name, checksumPrefix) {
			to[name] = v
		}
	}
}

// forward sends an allowed request to the bucket. It builds the request from
// what the policy checked and never from the URL the caller sent.
func (g *Gateway) forward(w http.ResponseWriter, r *http.Request, e *entry, req policy.Request) {
	up := store.Request{Method: r.Method, Key: req.Key, Query: req.Query, Header: http.Header{}}
	if req.Action == policy.ActionListObjects {
		up.Key = "" // the prefix is in the query
	}

	if r.Method == http.MethodPut || r.Method == http.MethodPost {
		// A body in AWS chunked form holds signatures between the data. Storing
		// it as it is would corrupt the object. WAL-G does not send it.
		sum := r.Header.Get("X-Amz-Content-Sha256")
		if strings.HasPrefix(sum, "STREAMING-") || r.Header.Get("X-Amz-Trailer") != "" ||
			strings.Contains(strings.ToLower(r.Header.Get("Content-Encoding")), "aws-chunked") {
			g.fail(w, e, http.StatusNotImplemented, "NotImplemented", "aws-chunked uploads are not supported")
			return
		}
		if r.ContentLength < 0 {
			g.fail(w, e, http.StatusLengthRequired, "MissingContentLength", "Content-Length is required")
			return
		}
		copyHeaders(up.Header, r.Header, writeHeaders)
		if sha256Hex.MatchString(sum) {
			up.SHA256 = sum // the bucket checks the body against it
		}
		up.Length = r.ContentLength
		up.Body = &counter{Reader: r.Body, n: &e.in}
	} else {
		copyHeaders(up.Header, r.Header, readHeaders)
	}
	if e.decision.WriteOnce {
		up.Header.Set("If-None-Match", "*")
	}

	bucket := g.bucket
	if e.decision.FromCopy {
		if g.copies == nil {
			// Not from the first bucket: the caller would take what is missing there
			// for the end of the WAL.
			g.fail(w, e, http.StatusServiceUnavailable, "ServiceUnavailable", "the gateway has no second bucket")
			return
		}
		bucket = g.copies.Bucket()
	}
	sent := time.Now()
	resp, err := bucket.Do(r.Context(), up)
	if err != nil {
		e.err = err
		g.fail(w, e, http.StatusBadGateway, "BadGateway", "the bucket did not answer")
		return
	}
	defer resp.Body.Close()
	g.metrics.bucketAnswered(time.Since(sent))

	body := io.Reader(resp.Body)
	switch code := resp.StatusCode; {
	case code >= 300 && code < 400 && code != http.StatusNotModified,
		code == http.StatusUnauthorized, code == http.StatusForbidden:
		// The bucket refused the gateway, not the caller. Passing a 403 on would
		// look like a refusal by policy.
		e.err = errors.New("bucket answered " + strconv.Itoa(code))
		g.fail(w, e, http.StatusBadGateway, "BadGateway", "the bucket refused the gateway")
		return
	case code == http.StatusNotFound && r.Method != http.MethodHead:
		// A restore takes "no such object" for the end of the WAL, so it must
		// mean exactly that. A missing bucket is a fault.
		small, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		if c := store.ErrorCode(small); err != nil || (c != "NoSuchKey" && c != "NoSuchUpload") {
			e.err = errors.New("bucket answered 404 " + c)
			g.fail(w, e, http.StatusBadGateway, "BadGateway", "the bucket is not available")
			return
		}
		body = bytes.NewReader(small)
	case code == http.StatusConflict && e.decision.WriteOnce:
		// Under a bucket lock, R2 says 409 where it says 412 otherwise: the object
		// is there. WAL-G must hear the same in both cases.
		small, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		if store.ErrorCode(small) == store.LockedCode {
			g.fail(w, e, http.StatusPreconditionFailed, "PreconditionFailed", "the object exists")
			return
		}
		body = bytes.NewReader(small)
	case code == http.StatusOK && e.decision.WriteOnce && g.copies != nil:
		defer g.copies.Add(req.Key)
	}

	copyHeaders(w.Header(), resp.Header, replyHeaders)
	e.status = resp.StatusCode
	w.WriteHeader(e.status)
	if e.out, err = io.Copy(w, body); err != nil {
		// Break the connection, so that the caller cannot take the part it got
		// for a whole object.
		e.err = err
		panic(http.ErrAbortHandler)
	}
}

func (g *Gateway) fail(w http.ResponseWriter, e *entry, status int, code, message string) {
	e.status = status
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(status)
	if e.method == http.MethodHead {
		return
	}
	body, _ := xml.Marshal(struct {
		XMLName xml.Name `xml:"Error"`
		Code    string
		Message string
	}{Code: code, Message: message})
	n, _ := w.Write(append([]byte(xml.Header), body...))
	e.out = int64(n)
}

// counter counts what the bucket client reads. That can go on for a moment
// after the bucket has answered, so the count is atomic.
type counter struct {
	io.Reader
	n *atomic.Int64
}

func (c *counter) Read(p []byte) (int, error) {
	n, err := c.Reader.Read(p)
	c.n.Add(int64(n))
	return n, err
}

// entry is one line of the log. It never holds a credential.
type entry struct {
	start                   time.Time
	method, remote, machine string
	action                  policy.Action
	lineage, key            string
	decision                policy.Decision
	status                  int
	in                      atomic.Int64
	out                     int64
	err                     error
	quiet                   bool // too frequent for the log
}

func (e *entry) finish(g *Gateway) {
	decision := "refuse"
	if e.decision.Allow {
		decision = "allow"
	}
	g.metrics.count(e, decision)
	attrs := []any{
		"machine", e.machine, "remote", e.remote, "lineage", e.lineage,
		"action", e.action, "object", e.key, "role", e.decision.Role,
		"decision", decision, "reason", e.decision.Reason, "status", e.status,
		"bytes_in", e.in.Load(), "bytes_out", e.out, "ms", time.Since(e.start).Milliseconds(),
	}
	level := slog.LevelInfo
	if e.quiet && e.err == nil {
		level = slog.LevelDebug
	}
	if !e.decision.Allow {
		level = slog.LevelWarn
	}
	if e.err != nil {
		level = slog.LevelError
		attrs = append(attrs, "error", e.err.Error())
	}
	g.log.Log(context.Background(), level, "request", attrs...)
}
