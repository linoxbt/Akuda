package pending

import (
	"errors"
	"testing"
)

func TestNote(t *testing.T) {
	dir := t.TempDir()
	open := func() *Note {
		t.Helper()
		n, err := Open(dir, "fork", "a")
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	n := open()
	if n.Mark != "" {
		t.Errorf("a new note has the mark %q", n.Mark)
	}
	if _, err := Open(dir, "fork", "a"); !errors.Is(err, ErrBusy) {
		t.Errorf("a second process got in: %v", err)
	}
	if err := errors.Join(n.Begin("frk_1"), n.Made("mch_1")); err != nil {
		t.Fatal(err)
	}
	n.lock.Close() // as if the process had ended
	n = open()
	if n.Mark != "frk_1" || n.Machine != "mch_1" {
		t.Errorf("after a crash the note is %q, %q", n.Mark, n.Machine)
	}
	if err := errors.Join(n.Done(), n.Done()); err != nil {
		t.Fatal(err)
	}
	n.lock.Close()
	if n = open(); n.Mark != "" {
		t.Errorf("after the end the mark is %q", n.Mark)
	}
}
