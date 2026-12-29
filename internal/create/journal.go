package create

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/linoxbt/akuda/internal/certs"
	"github.com/linoxbt/akuda/internal/store"
)

// Journal says how far the creation of a database has come. It holds the key and
// the password, so only its owner can read it, and it is removed at the end.
type Journal struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	CPUs     int      `json:"cpus"`
	Memory   string   `json:"memory"`
	DataDisk string   `json:"data_disk"`
	From     []string `json:"from"`
	Kit      string   `json:"kit"` // the recovery kit's file
	Key      string   `json:"key"`
	CAKey    string   `json:"ca_key"` // of the database's certificate authority
	Password string   `json:"password"`

	KitSaved bool   `json:"kit_saved"` // the user has confirmed it
	Started  bool   `json:"started"`   // things for Lineage can be on the server
	Lineage  string `json:"lineage"`
	Machine  string `json:"machine"`

	file string
	lock *os.File
}

// Kit is the recovery kit. Without its key the backups cannot be read.
type Kit struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Key  string `json:"key"`
	// CAKey signs the certificates that the database's clients accept. A kit from
	// before 29 December 2026 has none, see Authority.
	CAKey string `json:"ca_key,omitempty"`
}

// Authority returns the database's certificate authority.
func (k Kit) Authority() (certs.Authority, error) {
	key := k.CAKey
	if key == "" {
		var err error
		if key, err = certs.DeriveKey(k.Key); err != nil {
			return certs.Authority{}, err
		}
	}
	return certs.NewAuthority(k.ID, key)
}

func (j *Journal) kit() Kit { return Kit{ID: j.ID, Name: j.Name, Key: j.Key, CAKey: j.CAKey} }

// Authority returns the certificate authority of the database.
func (j *Journal) Authority() (certs.Authority, error) { return j.kit().Authority() }

// ErrBusy means that another process is creating the database.
var ErrBusy = errors.New("another akuda create is at work on it")

// OpenJournal returns the journal of an unfinished creation of the database, or a
// new one with a new ID, key and password. It keeps others out until the process
// ends. The new one is written by Save.
func OpenJournal(dir, name string) (j *Journal, unfinished bool, err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, false, err
	}
	file := filepath.Join(dir, "create-"+name+".json")
	lock, err := os.OpenFile(file+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, false, fmt.Errorf("%s: %w", name, ErrBusy)
	}
	raw, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return &Journal{ID: store.NewDatabaseID(time.Now()), Name: name, Key: random(32), CAKey: certs.NewKey(), Password: random(16), file: file, lock: lock}, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	j = &Journal{file: file, lock: lock}
	if err := json.Unmarshal(raw, j); err != nil || j.Name != name || j.ID == "" || j.Key == "" {
		return nil, false, fmt.Errorf("%s is damaged", file) // the error could quote the key
	}
	return j, true, nil
}

func random(bytes int) string {
	raw := make([]byte, bytes)
	rand.Read(raw)
	return hex.EncodeToString(raw)
}

// Save writes the journal so that a crash leaves the old one or the new one.
func (j *Journal) Save() error {
	raw, err := json.Marshal(j)
	if err != nil {
		return err
	}
	tmp := j.file + ".tmp"
	if err := writeSynced(tmp, raw, os.O_TRUNC); err != nil {
		return err
	}
	return os.Rename(tmp, j.file)
}

// Done removes the journal.
func (j *Journal) Done() error { return os.Remove(j.file) }

// WriteKit writes the recovery kit. It never writes over a file: that could be
// the only copy of another key.
func (j *Journal) WriteKit() error {
	raw, err := json.MarshalIndent(j.kit(), "", "  ")
	if err != nil {
		return err
	}
	err = writeSynced(j.Kit, append(raw, '\n'), os.O_EXCL)
	if errors.Is(err, fs.ErrExist) {
		var kit Kit
		old, readErr := os.ReadFile(j.Kit)
		if readErr == nil && json.Unmarshal(old, &kit) == nil && kit == j.kit() {
			return nil
		}
		return fmt.Errorf("%s exists and is not the kit of this database. Move it away or choose another file with --kit", j.Kit)
	}
	return err
}

func writeSynced(name string, content []byte, flag int) error {
	f, err := os.OpenFile(name, os.O_CREATE|os.O_WRONLY|flag, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(content)
	return errors.Join(err, f.Sync(), f.Close())
}
