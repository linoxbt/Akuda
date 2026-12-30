package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/linoxbt/akuda/internal/policy"
)

// Machine is machines/<machine_id>.json.
type Machine struct {
	Machine   string     `json:"machine"`
	Own       *string    `json:"own"`
	Read      []string   `json:"read"`
	ReadUntil *time.Time `json:"read_until"`
	// ReadFrom is FromCopy if its reads go to the second bucket.
	ReadFrom string `json:"read_from,omitempty"`
}

// FromCopy is a value of Machine.ReadFrom.
const FromCopy = "copy"

// Lineage is lineages/<lineage_id>/meta.json.
type Lineage struct {
	ID           string     `json:"id"`
	DB           string     `json:"db"`
	OwnerMachine string     `json:"owner_machine"`
	Reason       string     `json:"reason"`
	Parent       *string    `json:"parent"`
	RestoredTo   *time.Time `json:"restored_to"`
	CreatedAt    time.Time  `json:"created_at"`
	Signature    string     `json:"signature,omitempty"` // see Signer
}

// virtax's IDs look like mch_2509f0298d8998c51df5.
var machineID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func machineKey(id string) (string, error) {
	if !machineID.MatchString(id) {
		return "", fmt.Errorf("machine ID %q is not valid", id)
	}
	return "akuda/v1/machines/" + id + ".json", nil
}

func lineageKey(id string) (string, error) {
	if !policy.ValidLineageID(id) {
		return "", fmt.Errorf("lineage ID %q is not valid", id)
	}
	return "akuda/v1/lineages/" + id + "/meta.json", nil
}

// GetMachine reads a machine record. The error is ErrNotFound only if there is
// none.
func (b *Bucket) GetMachine(ctx context.Context, id string) (Machine, error) {
	key, err := machineKey(id)
	if err != nil {
		return Machine{}, err
	}
	var m Machine
	if err := b.getJSON(ctx, key, &m); err != nil {
		return Machine{}, err
	}
	if m.Machine != id {
		return Machine{}, fmt.Errorf("%s is about machine %q", key, m.Machine)
	}
	return m, nil
}

// GetLineage reads a lineage record. The error is ErrNotFound only if there is
// none.
func (b *Bucket) GetLineage(ctx context.Context, id string) (Lineage, error) {
	key, err := lineageKey(id)
	if err != nil {
		return Lineage{}, err
	}
	var l Lineage
	if err := b.getJSON(ctx, key, &l); err != nil {
		return Lineage{}, err
	}
	if l.ID != id {
		return Lineage{}, fmt.Errorf("%s is about lineage %q", key, l.ID)
	}
	return l, nil
}

// CreateLineage signs and writes a lineage record, which happens once in its life. It
// returns ErrConflict if the lineage has an owner already.
func (b *Bucket) CreateLineage(ctx context.Context, l Lineage, s Signer) error {
	key, err := lineageKey(l.ID)
	if err != nil {
		return err
	}
	if l.Signature, err = s.lineage(l); err != nil {
		return err
	}
	return b.createJSON(ctx, key, l)
}

// CreateMachine writes the record of a machine that has none yet.
func (b *Bucket) CreateMachine(ctx context.Context, m Machine) error {
	key, err := machineKey(m.Machine)
	if err != nil {
		return err
	}
	return b.createJSON(ctx, key, m)
}

// DeleteMachine removes the record of a machine that is gone. It is not an error
// if there is none.
func (b *Bucket) DeleteMachine(ctx context.Context, id string) error {
	key, err := machineKey(id)
	if err != nil {
		return err
	}
	return b.delete(ctx, key)
}

// Machines returns the records of all machines that have one.
func (b *Bucket) Machines(ctx context.Context) ([]Machine, error) {
	const root = "akuda/v1/machines/"
	objects, err := b.List(ctx, root)
	if err != nil {
		return nil, err
	}
	all := make([]Machine, len(objects))
	at := make([]int, len(objects))
	for i := range at {
		at[i] = i
	}
	err = Each(ctx, 16, at, func(ctx context.Context, i int) error {
		m, err := b.GetMachine(ctx, strings.TrimSuffix(strings.TrimPrefix(objects[i].Key, root), ".json"))
		if err == nil {
			all[i] = m
		} else if !errors.Is(err, ErrNotFound) { // removed since the listing
			return err
		}
		return nil
	})
	return all, err
}

const drillTime = "20060102T150405.000Z"

// LastDrill returns when the database's last drill began, or zero if there was none.
func (b *Bucket) LastDrill(ctx context.Context, db string) (time.Time, error) {
	root := "akuda/v1/drills/" + db + "/"
	objects, err := b.List(ctx, root)
	if err != nil || len(objects) == 0 {
		return time.Time{}, err
	}
	name := strings.TrimSuffix(strings.TrimPrefix(objects[len(objects)-1].Key, root), ".json")
	return time.Parse(drillTime, name)
}

// CreateDrill writes drills/<db_id>/<timestamp>.json.
func (b *Bucket) CreateDrill(ctx context.Context, db string, at time.Time, record any) error {
	if !databaseID.MatchString(db) {
		return fmt.Errorf("database ID %q is not valid", db)
	}
	return b.createJSON(ctx, "akuda/v1/drills/"+db+"/"+at.UTC().Format(drillTime)+".json", record)
}

func (b *Bucket) getJSON(ctx context.Context, key string, into any) error {
	raw, _, err := b.getSmall(ctx, key)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return fmt.Errorf("%s: %w", key, err)
	}
	return nil
}

func (b *Bucket) createJSON(ctx context.Context, key string, record any) error {
	raw, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return b.putRecord(ctx, key, raw, "If-None-Match", "*")
}

// Database is databases/<db_id>.json.
type Database struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	PGMajor        int      `json:"pg_major"`
	CPUs           int      `json:"cpus"`
	Memory         string   `json:"memory"`
	DataDisk       string   `json:"data_disk"`
	CurrentLineage string   `json:"current_lineage"`
	History        []Tenure `json:"history"`
	// ZeroLoss is the lineage whose commits all wait for a second server, or "". It is
	// written after they begin to, and removed before they stop.
	ZeroLoss string `json:"zero_loss,omitempty"`
}

// Tenure says since when a lineage is the database's current one. It ends where
// the next one begins.
type Tenure struct {
	Lineage string    `json:"lineage"`
	From    time.Time `json:"from"`
}

var databaseID = regexp.MustCompile(`^db_[A-Za-z0-9]{1,64}$`)

func databaseKey(id string) (string, error) {
	if !databaseID.MatchString(id) {
		return "", fmt.Errorf("database ID %q is not valid", id)
	}
	return "akuda/v1/databases/" + id + ".json", nil
}

// GetDatabase reads a database record, and the version that ReplaceDatabase
// needs. The error is ErrNotFound only if there is none.
func (b *Bucket) GetDatabase(ctx context.Context, id string) (d Database, version string, err error) {
	key, err := databaseKey(id)
	if err != nil {
		return d, "", err
	}
	raw, version, err := b.getSmall(ctx, key)
	if err != nil {
		return d, "", err
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		return d, "", fmt.Errorf("%s: %w", key, err)
	}
	if d.ID != id || version == "" {
		return d, "", fmt.Errorf("%s is about database %q, version %q", key, d.ID, version)
	}
	return d, version, nil
}

// CreateDatabase writes the record of a new database. It returns ErrConflict if
// there is one with this ID.
func (b *Bucket) CreateDatabase(ctx context.Context, d Database) error {
	key, err := databaseKey(d.ID)
	if err != nil {
		return err
	}
	return b.createJSON(ctx, key, d)
}

// FindDatabase looks a database up by its name. The error is ErrNotFound if there
// is none. Names are unique only as far as akuda create checks them, so two with
// the same name are an error and not a guess.
func (b *Bucket) FindDatabase(ctx context.Context, name string) (Database, error) {
	const root = "akuda/v1/databases/"
	objects, err := b.List(ctx, root)
	if err != nil {
		return Database{}, err
	}
	var found []Database
	for _, o := range objects {
		id, ok := strings.CutSuffix(strings.TrimPrefix(o.Key, root), ".json")
		if !ok || !databaseID.MatchString(id) {
			continue
		}
		d, _, err := b.GetDatabase(ctx, id)
		if errors.Is(err, ErrNotFound) {
			continue // removed since the listing
		}
		if err != nil {
			return Database{}, err
		}
		if d.Name == name {
			found = append(found, d)
		}
	}
	switch len(found) {
	case 0:
		return Database{}, fmt.Errorf("database %q: %w", name, ErrNotFound)
	case 1:
		return found[0], nil
	}
	return Database{}, fmt.Errorf("%d databases are called %q: %s and %s", len(found), name, found[0].ID, found[1].ID)
}

// DatabaseVersion returns the version of a database record, or "" if there is none, and
// the lineage that it names.
func (b *Bucket) DatabaseVersion(ctx context.Context, id string) (version, lineage string, err error) {
	key, err := databaseKey(id)
	if err != nil {
		return "", "", err
	}
	raw, version, err := b.getSmall(ctx, key)
	if errors.Is(err, ErrNotFound) {
		return "", "", nil
	}
	var d Database
	_ = json.Unmarshal(raw, &d)
	return version, d.CurrentLineage, err
}

// ReplaceDatabase writes a database record over the version that was read. It
// returns ErrConflict if somebody else has changed it since, and ErrUnclear if
// nobody can say whether it was written. The version "" means that there was none.
func (b *Bucket) ReplaceDatabase(ctx context.Context, d Database, version string) error {
	key, err := databaseKey(d.ID)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	if version == "" {
		return b.putRecord(ctx, key, raw, "If-None-Match", "*")
	}
	return b.putRecord(ctx, key, raw, "If-Match", version)
}
