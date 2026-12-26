package store

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"time"

	"github.com/linoxbt/akuda/internal/policy"
)

// Machine is machines/<machine_id>.json.
type Machine struct {
	Machine   string     `json:"machine"`
	Own       *string    `json:"own"`
	Read      []string   `json:"read"`
	ReadUntil *time.Time `json:"read_until"`
}

// Lineage is lineages/<lineage_id>/meta.json.
type Lineage struct {
	ID           string     `json:"id"`
	DB           string     `json:"db"`
	OwnerMachine string     `json:"owner_machine"`
	Reason       string     `json:"reason"`
	Parent       *string    `json:"parent"`
	RestoredTo   *time.Time `json:"restored_to"`
	CreatedAt    time.Time  `json:"created_at"`
}

// virtax's docs show IDs such as mch_4e2d81f6a09c4b37d512.
// TODO(server): confirm the form against a real WhoIs answer.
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

// CreateLineage writes a lineage record, which happens once in its life. It
// returns ErrConflict if the lineage has an owner already.
func (b *Bucket) CreateLineage(ctx context.Context, l Lineage) error {
	key, err := lineageKey(l.ID)
	if err != nil {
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
	return b.putSmall(ctx, key, raw, "If-None-Match", "*")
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

// ReplaceDatabase writes a database record over the version that was read. It
// returns ErrConflict if the record has changed since.
func (b *Bucket) ReplaceDatabase(ctx context.Context, d Database, version string) error {
	key, err := databaseKey(d.ID)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	return b.putSmall(ctx, key, raw, "If-Match", version)
}
