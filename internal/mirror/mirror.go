// Package mirror keeps a second copy of the archives in another bucket.
package mirror

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/linoxbt/akuda/internal/store"
)

const (
	workers      = 4
	recordsEvery = time.Minute
	compareEvery = time.Hour
	retryAfter   = 15 * time.Second
	copyTimeout  = time.Hour // for one object

	lineages  = "akuda/v1/lineages/"
	databases = "akuda/v1/databases/"
	machines  = "akuda/v1/machines/"
	sentinel  = "_backup_stop_sentinel.json"
)

// Mirror copies objects from one bucket to another. It writes an object of an archive
// only if there is none, and never deletes. What waits to be copied is only in memory:
// the comparison at the start and every hour finds what was forgotten.
type Mirror struct {
	from, to *store.Bucket
	log      *slog.Logger

	mu      sync.Mutex
	waiting map[string]int // key to how often it was tried
	known   map[string]bool
	seen    map[string]time.Time // records, and which version was copied
	wake    chan struct{}

	copied, failed atomic.Int64
}

func New(from, to *store.Bucket, log *slog.Logger) *Mirror {
	return &Mirror{from: from, to: to, log: log, waiting: map[string]int{}, known: map[string]bool{}, seen: map[string]time.Time{}, wake: make(chan struct{}, 1)}
}

// Bucket is the second bucket.
func (m *Mirror) Bucket() *store.Bucket { return m.to }

// Waiting is how many objects are still to be copied, as far as is known.
func (m *Mirror) Waiting() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.waiting)
}

// Done counts the objects that were copied and the tries that failed.
func (m *Mirror) Done() (copied, failed int64) { return m.copied.Load(), m.failed.Load() }

// Add notes an object that is new in the first bucket. It does not wait.
func (m *Mirror) Add(key string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.add(key)
	// akuda writes a lineage's own records past the gateway.
	if parts := strings.SplitN(strings.TrimPrefix(key, lineages), "/", 2); len(parts) == 2 && !m.known[parts[0]] {
		m.known[parts[0]] = true
		m.add(lineages + parts[0] + "/meta.json")
	}
}

func (m *Mirror) add(key string) {
	if _, there := m.waiting[key]; !there {
		m.waiting[key] = 0
	}
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// Run copies until ctx ends.
func (m *Mirror) Run(ctx context.Context) {
	records, compare := time.Time{}, time.Time{}
	for ctx.Err() == nil {
		if time.Since(compare) >= compareEvery {
			compare = time.Now()
			if err := m.Compare(ctx); err != nil {
				m.log.Error("the buckets cannot be compared", "error", err.Error())
				compare = compare.Add(recordsEvery - compareEvery)
			}
		}
		if time.Since(records) >= recordsEvery {
			records = time.Now()
			if err := m.Records(ctx); err != nil {
				m.log.Error("the records cannot be copied", "error", err.Error())
			}
		}
		again := m.Drain(ctx)
		wait := recordsEvery
		if again {
			wait = retryAfter
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		case <-m.wakeUnless(again):
		}
	}
}

// wakeUnless returns no channel after a failure, so that a bucket that does not answer is
// not asked without a pause.
func (m *Mirror) wakeUnless(failed bool) <-chan struct{} {
	if failed {
		return nil
	}
	return m.wake
}

// Drain copies what waits. It returns true if something has to be tried again.
func (m *Mirror) Drain(ctx context.Context) (again bool) {
	m.mu.Lock()
	keys := make([]string, 0, len(m.waiting))
	for key := range m.waiting {
		keys = append(keys, key)
	}
	m.mu.Unlock()
	_ = store.Each(ctx, workers, keys, func(ctx context.Context, key string) error {
		err := m.copy(ctx, key)
		m.mu.Lock()
		defer m.mu.Unlock()
		if err == nil {
			delete(m.waiting, key)
			return nil
		}
		m.waiting[key]++
		if errors.Is(err, store.ErrNotFound) && m.waiting[key] >= 10 {
			delete(m.waiting, key) // removed since, or never written
			return nil
		}
		again = true
		if !errors.Is(err, store.ErrNotFound) {
			m.failed.Add(1)
			m.log.Error("cannot copy to the second bucket", "object", key, "try", m.waiting[key], "error", err.Error())
		}
		return nil // the others go on
	})
	return again
}

// Compare notes every archived object that the second bucket does not have.
func (m *Mirror) Compare(ctx context.Context) error {
	here, err := m.from.List(ctx, lineages)
	if err != nil {
		return err
	}
	there, err := m.to.List(ctx, lineages)
	if err != nil {
		return err
	}
	sizes := make(map[string]int64, len(there))
	for _, o := range there {
		sizes[o.Key] = o.Size
	}
	missing := 0
	for _, o := range here {
		size, ok := sizes[o.Key]
		switch {
		case strings.HasPrefix(o.Key, lineages+"lock-check/"):
		case !ok:
			missing++
			m.Add(o.Key)
		case size != o.Size:
			m.failed.Add(1)
			m.log.Error("the buckets differ, and the second one is left as it is", "object", o.Key, "size", o.Size, "size_in_copy", size)
		}
	}
	m.log.Info("compared the two buckets", "objects", len(here), "missing_in_copy", missing)
	return nil
}

// Records copies the records of databases and of the owners among the machines, which
// akuda writes past the gateway. Those of a database change.
func (m *Mirror) Records(ctx context.Context) error {
	var errs []error
	for _, prefix := range []string{databases, machines} {
		objects, err := m.from.List(ctx, prefix)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, o := range objects {
			if m.seen[o.Key].Equal(o.LastModified) {
				continue
			}
			if err := m.record(ctx, o.Key); err != nil && !errors.Is(err, store.ErrNotFound) {
				errs = append(errs, err)
				continue
			}
			m.seen[o.Key] = o.LastModified
		}
	}
	return errors.Join(errs...)
}

func (m *Mirror) record(ctx context.Context, key string) error {
	raw, err := get(ctx, m.from, key, 1<<20)
	if err != nil {
		return err
	}
	var r struct {
		Own     *string
		History []struct{ Lineage string }
	}
	if json.Unmarshal(raw, &r) != nil || strings.HasPrefix(key, machines) && r.Own == nil {
		return nil // a fork or a drill, which nobody restores
	}
	resp, err := m.to.Do(ctx, store.Request{Method: http.MethodPut, Key: key, Body: strings.NewReader(string(raw)), Length: int64(len(raw)), Header: http.Header{"Content-Type": {"application/json"}}})
	if err != nil {
		return err
	}
	if err := answered(resp, key); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range r.History {
		m.add(lineages + t.Lineage + "/meta.json")
		m.add(lineages + t.Lineage + "/current.json") // comes a moment after this record
	}
	return nil
}

var sentinelKey = regexp.MustCompile(`/walg/basebackups_005/[^/]+` + regexp.QuoteMeta(sentinel) + `$`)

// copy copies one object, unless it is there. WAL-G takes a backup with a sentinel for
// whole, so everything else of the backup goes first.
func (m *Mirror) copy(ctx context.Context, key string) error {
	if sentinelKey.MatchString(key) {
		folder := strings.TrimSuffix(key, sentinel) + "/"
		here, err := m.from.List(ctx, folder)
		if err != nil {
			return err
		}
		there, err := m.to.List(ctx, folder)
		if err != nil {
			return err
		}
		have := map[string]bool{}
		for _, o := range there {
			have[o.Key] = true
		}
		for _, o := range here {
			if !have[o.Key] {
				if err := m.one(ctx, o.Key); err != nil {
					return err
				}
			}
		}
	}
	return m.one(ctx, key)
}

func (m *Mirror) one(ctx context.Context, key string) error {
	ctx, cancel := context.WithTimeout(ctx, copyTimeout)
	defer cancel()
	resp, err := m.from.Do(ctx, store.Request{Method: http.MethodGet, Key: key})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return answered(resp, key)
	}
	if resp.ContentLength < 0 {
		return fmt.Errorf("%s: the bucket does not say how long it is", key)
	}
	header := http.Header{"If-None-Match": {"*"}}
	if sum, err := hex.DecodeString(strings.Trim(resp.Header.Get("ETag"), `"`)); err == nil && len(sum) == 16 {
		// Of an object that was uploaded in one piece, this is the MD5. The second
		// bucket then refuses anything else.
		header.Set("Content-Md5", base64.StdEncoding.EncodeToString(sum))
	}
	put, err := m.to.Do(ctx, store.Request{Method: http.MethodPut, Key: key, Body: resp.Body, Length: resp.ContentLength, Header: header})
	if err != nil {
		return err
	}
	if put.StatusCode == http.StatusPreconditionFailed || put.StatusCode == http.StatusConflict {
		put.Body.Close()
		return nil // it is there
	}
	if err := answered(put, key); err != nil {
		return err
	}
	m.copied.Add(1)
	m.log.Info("copied", "object", key, "bytes", resp.ContentLength)
	return nil
}

func get(ctx context.Context, b *store.Bucket, key string, most int64) ([]byte, error) {
	resp, err := b.Do(ctx, store.Request{Method: http.MethodGet, Key: key})
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, answered(resp, key)
	}
	defer resp.Body.Close()
	return io.ReadAll(io.LimitReader(resp.Body, most))
}

// answered closes the answer and turns it into an error, or nil for 200.
func answered(resp *http.Response, key string) error {
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	code := store.ErrorCode(body)
	switch {
	case resp.StatusCode == http.StatusOK:
		return nil
	case resp.StatusCode == http.StatusNotFound && code == "NoSuchKey":
		return fmt.Errorf("%s: %w", key, store.ErrNotFound)
	}
	return fmt.Errorf("%s: bucket answered %d %s", key, resp.StatusCode, code)
}
