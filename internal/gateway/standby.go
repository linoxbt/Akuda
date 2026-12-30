package gateway

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/linoxbt/akuda/internal/policy"
	"github.com/linoxbt/akuda/internal/standbyfiles"
)

// FirstHeader names the first WAL segment that was received. The standby takes older ones
// from the bucket, and never a newer one: the old primary can go on archiving there.
const FirstHeader = "X-Akuda-First"

func isFolder(path string) (bool, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil && info.IsDir(), err
}

func exists(path string) (bool, error) {
	_, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// getReceived hands a WAL file to the standby of this server. 404 means that it was not
// received in full, and any doubt is 503.
func (g *Gateway) getReceived(w http.ResponseWriter, e *entry, machine, name string) {
	folder := filepath.Join(g.received, machine)
	doubt := func(err error) {
		e.err = err
		g.fail(w, e, http.StatusServiceUnavailable, "ServiceUnavailable", "the received WAL cannot be read")
	}
	// Before the files: a partial one that is looked at after this does not change.
	stopped, err := exists(filepath.Join(folder, standbyfiles.Stopped))
	if err != nil {
		doubt(err)
		return
	}
	segments, partial, err := standbyfiles.Segments(folder)
	if err != nil {
		doubt(err)
		return
	}
	first := strings.TrimSuffix(partial, standbyfiles.Partial)
	if len(segments) > 0 {
		first = segments[0]
	}
	w.Header().Set(FirstHeader, first)
	complete, err := exists(filepath.Join(folder, name))
	if err != nil {
		doubt(err)
		return
	}
	file := policy.Received(name, complete, partial == name+standbyfiles.Partial, stopped)
	if file == "" {
		e.quiet = true // the standby asks twice a second for the next one
		g.fail(w, e, http.StatusNotFound, "NoSuchKey", "not received yet")
		return
	}
	f, err := os.Open(filepath.Join(folder, file))
	if err != nil {
		doubt(err)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		doubt(err)
		return
	}
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	e.status = http.StatusOK
	w.WriteHeader(e.status)
	if e.out, err = io.Copy(w, f); err != nil {
		e.err = err
		panic(http.ErrAbortHandler)
	}
}

// Current is the answer to GET /current.
type Current struct {
	Current bool `json:"current"` // the caller's lineage is the database's current one
}

// current says whether another server has taken the caller's database over.
func (g *Gateway) current(w http.ResponseWriter, r *http.Request, e *entry, lineage string) {
	l, err := g.bucket.GetLineage(r.Context(), lineage)
	if err == nil {
		db, _, dbErr := g.bucket.GetDatabase(r.Context(), l.DB)
		if err = dbErr; err == nil {
			body, _ := json.Marshal(Current{db.CurrentLineage == lineage})
			w.Header().Set("Content-Type", "application/json")
			e.status = http.StatusOK
			n, _ := w.Write(append(body, '\n'))
			e.out = int64(n)
			return
		}
	}
	e.err = err
	g.fail(w, e, http.StatusServiceUnavailable, "ServiceUnavailable", "the database's record cannot be read")
}
