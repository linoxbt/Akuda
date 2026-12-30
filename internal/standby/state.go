// Package standby is the second server's part of the zero-loss mode: the receiver, which
// confirms each commit of the primary, the standby machine, the keeper that lets it sleep,
// and the takeover.
package standby

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/linoxbt/akuda/internal/standbyfiles"
)

// Link is what akuda zero-loss writes on the primary's server, and what the second
// server needs to receive its WAL. It holds the password of the receiver's role.
type Link struct {
	Database string `json:"database"` // ID
	Name     string `json:"name"`
	Lineage  string `json:"lineage"`
	Host     string `json:"host"` // of the receiver's own port
	Port     int    `json:"port"`
	Password string `json:"password"`
	Clients  string `json:"clients"` // address and port that clients use, or ""
}

// Setup is what does not change once a standby is made. The kit's key is in a file of its
// own next to it.
type Setup struct {
	Link    Link     `json:"link"`
	Lineage string   `json:"lineage"` // that the standby owns after a takeover, and that marks its parts
	Machine string   `json:"machine"`
	From    []string `json:"from"` // who may call its port
	Kit     string   `json:"kit"`

	WakeEvery  time.Duration `json:"wake_every"`
	SleepEvery time.Duration `json:"sleep_every"`
	WakeAt     int           `json:"wake_at_segments"`
}

// Notes are what the keeper knows. Only the keeper writes them.
type Notes struct {
	At        time.Time  `json:"at"` // when it last looked
	Replayed  string     `json:"replayed"`
	CaughtUp  time.Time  `json:"caught_up"` // when the standby last had all complete segments
	LastSleep *time.Time `json:"last_sleep"`
	LastWake  *time.Time `json:"last_wake"`
	Sleeps    int        `json:"sleeps"`
	Problem   string     `json:"problem,omitempty"`
}

// Place is one standby's folder.
type Place struct{ folder string }

func At(name string) Place { return Place{filepath.Join(standbyfiles.Root, name)} }

func (p Place) file(name string) string { return filepath.Join(p.folder, name) }
func (p Place) wal() string             { return p.file("wal") }

// Exists says whether this server has, or had, a standby of the database.
func (p Place) Exists() (bool, error) { return exists(p.file("setup.json")) }

// Ready says whether the standby can take over. The receiver uses its final name only
// then, so commits do not wait before.
func (p Place) Ready() (bool, error) { return exists(p.file("ready")) }

// Fenced says whether a takeover has begun. It can never be undone.
func (p Place) Fenced() (bool, error) { return exists(p.file("fence")) }

func (p Place) Setup() (s Setup, err error) { return s, readJSON(p.file("setup.json"), &s) }

func (p Place) Notes() (n Notes, err error) {
	err = readJSON(p.file("notes.json"), &n)
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	return n, err
}

func exists(name string) (bool, error) {
	_, err := os.Stat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func readJSON(name string, into any) error {
	raw, err := os.ReadFile(name)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return fmt.Errorf("%s is damaged", name) // the error could quote a password
	}
	return nil
}

func writeJSON(name string, value any) error {
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return write(name, append(raw, '\n'), 0o600)
}

// write replaces a file, and returns once the new one would survive a loss of power.
func write(name string, content []byte, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(name), ".new-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(content)
	if err = errors.Join(err, f.Chmod(mode), f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), name); err != nil {
		return err
	}
	return syncFolder(filepath.Dir(name))
}

func syncFolder(name string) error {
	f, err := os.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

// errHeld means that another process has the lock.
var errHeld = errors.New("another process holds the lock")

// lock takes a lock that ends with the process, or with the one that it becomes.
func (p Place) lock(name string, patience time.Duration) (*os.File, error) {
	f, err := os.OpenFile(p.file(name), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for end := time.Now().Add(patience); ; time.Sleep(20 * time.Millisecond) {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) || time.Now().After(end) {
			f.Close()
			if errors.Is(err, syscall.EWOULDBLOCK) {
				err = errHeld
			}
			return nil, fmt.Errorf("%s: %w", p.file(name), err)
		}
	}
}

const (
	receiverLock = "receiver.lock"
	keeperLock   = "keeper.lock"
	takeoverLock = "takeover.lock"
)

// segmentSize is that of every database of Akuda.
const segmentSize = 16 << 20

// received returns the complete segments, and the last file's segment, which can be a
// partial one. It is "" if there is nothing.
func (p Place) received() (complete []string, last string, err error) {
	complete, partial, err := standbyfiles.Segments(p.wal())
	if err != nil {
		return nil, "", err
	}
	if len(complete) > 0 {
		last = complete[len(complete)-1]
	}
	if partial != "" {
		last = strings.TrimSuffix(partial, standbyfiles.Partial)
	}
	return complete, last, nil
}

// place orders segments of one timeline or several by where they are in the WAL.
func place(segment string) string { return segment[8:] }
