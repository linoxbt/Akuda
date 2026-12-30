package store

import (
	"context"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/linoxbt/akuda/internal/policy"
)

// Signer signs the records that a restore relies on. Its key comes from the
// database's encryption key, which is in the recovery kit and never in the bucket. So
// whoever has only the bucket's keys cannot make a record that a restore believes.
type Signer struct{ key []byte }

// NewSigner takes the encryption key in hex.
func NewSigner(encryptionKey string) (Signer, error) {
	raw, err := hex.DecodeString(encryptionKey)
	if err != nil || len(raw) != 32 {
		return Signer{}, errors.New("the encryption key is not valid") // without quoting it
	}
	key, err := hkdf.Key(sha256.New, raw, nil, "akuda records v1", 32)
	return Signer{key}, err
}

// mac is over the record as JSON without a signature. The kind keeps a signature
// from being used for another sort of record.
func (s Signer) mac(kind string, unsigned any) (string, error) {
	if len(s.key) == 0 {
		return "", errors.New("there is no key to sign with")
	}
	raw, err := json.Marshal(unsigned)
	if err != nil {
		return "", err
	}
	h := hmac.New(sha256.New, s.key)
	h.Write([]byte(kind + "\n"))
	h.Write(raw)
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (s Signer) lineage(l Lineage) (string, error) { l.Signature = ""; return s.mac("lineage", l) }
func (s Signer) current(c Current) (string, error) { c.Signature = ""; return s.mac("current", c) }

func same(want string, err error, got string) bool {
	return err == nil && got != "" && hmac.Equal([]byte(want), []byte(got))
}

// Current is lineages/<lineage_id>/current.json. It is written once, when the lineage
// becomes the database's current one, and has all that a restore needs to know.
type Current struct {
	DB        string    `json:"db"`
	Name      string    `json:"name"`
	PGMajor   int       `json:"pg_major"`
	CPUs      int       `json:"cpus"`
	Memory    string    `json:"memory"`
	DataDisk  string    `json:"data_disk"`
	Lineage   string    `json:"lineage"`
	From      time.Time `json:"from"`
	Signature string    `json:"signature"`
}

func currentKey(id string) (string, error) {
	if !policy.ValidLineageID(id) {
		return "", fmt.Errorf("lineage ID %q is not valid", id)
	}
	return lineagesRoot + id + "/current.json", nil
}

const lineagesRoot = "akuda/v1/lineages/"

// SignHistory writes current.json for each lineage in the database's history that has
// none. So a database from before there were such records gets them with its next
// restore.
func (b *Bucket) SignHistory(ctx context.Context, d Database, s Signer) error {
	for _, t := range d.History {
		key, err := currentKey(t.Lineage)
		if err != nil {
			return err
		}
		c := Current{DB: d.ID, Name: d.Name, PGMajor: d.PGMajor, CPUs: d.CPUs, Memory: d.Memory, DataDisk: d.DataDisk, Lineage: t.Lineage, From: t.From.UTC()}
		if c.Signature, err = s.current(c); err != nil {
			return err
		}
		if err := b.createJSON(ctx, key, c); err != nil && !errors.Is(err, ErrConflict) {
			return err
		}
	}
	return nil
}

// LoadDatabase reads what a restore needs to know about a database: its history from
// the signed records, and the version of its changeable record, or "" if that is
// gone. Notes say where the changeable record was not believed.
func (b *Bucket) LoadDatabase(ctx context.Context, id string, s Signer) (d Database, version string, notes []string, err error) {
	key, err := databaseKey(id)
	if err != nil {
		return d, "", nil, err
	}
	var record Database
	readable := false
	raw, version, err := b.getSmall(ctx, key)
	switch {
	case errors.Is(err, ErrNotFound):
		version = ""
	case err != nil:
		return d, "", nil, err
	default:
		readable = json.Unmarshal(raw, &record) == nil && record.ID == id && len(record.History) > 0
	}
	became, genuine, err := b.signedHistory(ctx, id, s)
	if err != nil {
		return d, "", nil, err
	}
	if len(became) == 0 {
		switch {
		case version == "":
			return d, "", nil, ErrNotFound
		case !readable:
			return d, "", nil, fmt.Errorf("%s is damaged, and there are no signed records to use in its place", key)
		}
		return record, version, []string{"the record of " + record.Name + " is not signed, because an earlier version of Akuda made it. Whoever has the bucket's keys can have changed it"}, nil
	}

	newest := became[len(became)-1]
	d = Database{ID: id, Name: newest.Name, PGMajor: newest.PGMajor, CPUs: newest.CPUs, Memory: newest.Memory, DataDisk: newest.DataDisk, CurrentLineage: newest.Lineage}
	for _, c := range became {
		d.History = append(d.History, Tenure{c.Lineage, c.From})
	}
	if readable {
		// A restore changes the record first and signs right after. If it was killed
		// in between, the lineage is real, and its own record is signed.
		last := record.History[len(record.History)-1]
		if last.Lineage == record.CurrentLineage && last.From.After(newest.From) && genuine[last.Lineage] {
			d.CurrentLineage = last.Lineage
			d.History = append(d.History, last)
			notes = append(notes, "the restore that made "+last.Lineage+" was interrupted at its very end. It is used, because its own record is signed")
		}
	}
	switch {
	case version == "":
		notes = append(notes, "the record of "+d.Name+" is gone from the bucket. The signed records are used in its place")
	case !readable || !d.equal(record):
		notes = append(notes, "the record of "+d.Name+" in the bucket does not agree with the signed records, so somebody changed it. It is not believed")
	default:
		// Not signed itself. A takeover also looks for the mode's mark in the WAL.
		d.ZeroLoss = record.ZeroLoss
	}
	return d, version, notes, nil
}

func (d Database) equal(o Database) bool {
	return d.Name == o.Name && d.PGMajor == o.PGMajor && d.CPUs == o.CPUs && d.Memory == o.Memory && d.DataDisk == o.DataDisk && d.CurrentLineage == o.CurrentLineage &&
		slices.EqualFunc(d.History, o.History, func(x, y Tenure) bool { return x.Lineage == y.Lineage && x.From.Equal(y.From) })
}

// signedHistory finds the lineages that have been the database's current one, oldest
// first, and those that have a signed record at all. It passes over what is not
// signed: anybody with the bucket's keys can add that.
func (b *Bucket) signedHistory(ctx context.Context, id string, s Signer) (became []Current, genuine map[string]bool, err error) {
	folders, err := b.Folders(ctx, lineagesRoot)
	if err != nil {
		return nil, nil, err
	}
	genuine = map[string]bool{}
	var mu sync.Mutex
	err = Each(ctx, 16, folders, func(ctx context.Context, folder string) error {
		name := strings.TrimSuffix(strings.TrimPrefix(folder, lineagesRoot), "/")
		if !policy.ValidLineageID(name) {
			return nil
		}
		var l Lineage
		var c Current
		if ok, err := b.readable(ctx, folder+"meta.json", &l); err != nil {
			return err
		} else if ok && l.DB == id && l.ID == name {
			if want, err := s.lineage(l); same(want, err, l.Signature) {
				mu.Lock()
				genuine[name] = true
				mu.Unlock()
			}
		}
		ok, err := b.readable(ctx, folder+"current.json", &c)
		if err != nil || !ok || c.DB != id || c.Lineage != name {
			return err
		}
		if want, err := s.current(c); same(want, err, c.Signature) {
			mu.Lock()
			became = append(became, c)
			mu.Unlock()
		}
		return nil
	})
	slices.SortFunc(became, func(x, y Current) int { return x.From.Compare(y.From) })
	return became, genuine, err
}

// readable reads a JSON object. It returns false if there is none or if it is not
// JSON, and an error if nobody can tell.
func (b *Bucket) readable(ctx context.Context, key string, into any) (bool, error) {
	raw, _, err := b.getSmall(ctx, key)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return json.Unmarshal(raw, into) == nil, nil
}

// Each runs f for every item, at most n at the same time. It returns the first error,
// after which it starts no more.
func Each[T any](ctx context.Context, n int, items []T, f func(context.Context, T) error) error {
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	slots := make(chan struct{}, n)
	var wait sync.WaitGroup
	for _, item := range items {
		slots <- struct{}{}
		if ctx.Err() != nil {
			break
		}
		wait.Add(1)
		go func() {
			defer func() { <-slots; wait.Done() }()
			if err := f(ctx, item); err != nil {
				stop(err)
			}
		}()
	}
	wait.Wait()
	return context.Cause(ctx)
}
