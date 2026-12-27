// Package pending notes on this computer that something is being made, so that a
// rerun after a crash can remove what is left of it.
package pending

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// ErrBusy means that another process is at the same work.
var ErrBusy = errors.New("another akuda is at work on it")

// Note is the note of one piece of work.
type Note struct {
	// Mark is what the last try, which did not finish, marked its things with.
	// It is empty if there was none.
	Mark    string `json:"mark"`
	Machine string `json:"machine"` // the machine it made, if it came that far

	file string
	lock *os.File
}

// Open reads the note, and keeps others out until the process ends.
func Open(dir, work, name string) (*Note, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	n := &Note{file: filepath.Join(dir, work+"-"+name+".json")}
	var err error
	if n.lock, err = os.OpenFile(n.file+".lock", os.O_CREATE|os.O_RDWR, 0o600); err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(n.lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		n.lock.Close()
		return nil, fmt.Errorf("%s %s: %w", work, name, ErrBusy)
	}
	raw, err := os.ReadFile(n.file)
	if errors.Is(err, fs.ErrNotExist) {
		return n, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, n)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", n.file, err)
	}
	return n, nil
}

// Begin notes the mark of this try, before anything is made with it.
func (n *Note) Begin(mark string) error {
	n.Mark, n.Machine = mark, ""
	return n.save()
}

// Made notes the machine, before it gets a record.
func (n *Note) Made(machine string) error {
	n.Machine = machine
	return n.save()
}

func (n *Note) save() error {
	raw, err := json.Marshal(n)
	if err != nil {
		return err
	}
	tmp := n.file + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(raw)
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(tmp, n.file)
}

// Done says that nothing is left over.
func (n *Note) Done() error {
	if err := os.Remove(n.file); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
