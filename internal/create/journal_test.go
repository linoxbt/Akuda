package create

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/linoxbt/akuda/internal/walg"
)

func TestJournal(t *testing.T) {
	dir := t.TempDir()
	j, unfinished, err := OpenJournal(dir, "shop")
	if err != nil || unfinished || !walg.ValidKey(j.Key) || len(j.Password) != 32 {
		t.Fatal(unfinished, err)
	}
	if _, _, err := OpenJournal(dir, "shop"); !errors.Is(err, ErrBusy) {
		t.Errorf("a second one at the same time: %v", err)
	}
	j.Machine, j.Kit = "mch_1", filepath.Join(dir, "kit.json")
	if err := j.Save(); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(j.file); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("%v %v", info, err)
	}
	j.lock.Close()

	again, unfinished, err := OpenJournal(dir, "shop")
	if err != nil || !unfinished || again.ID != j.ID || again.Key != j.Key || again.Machine != "mch_1" {
		t.Fatalf("%v %v", unfinished, err)
	}
	if err := again.Done(); err != nil {
		t.Fatal(err)
	}
	again.lock.Close()
	if next, unfinished, err := OpenJournal(dir, "shop"); err != nil || unfinished || next.Key == j.Key {
		t.Errorf("after the end: %v %v", unfinished, err)
	}
}

func TestKitIsNeverOverwritten(t *testing.T) {
	file := filepath.Join(t.TempDir(), "shop.recovery.json")
	a, b := Journal{ID: "db_A", Name: "shop", Key: "a", Kit: file}, Journal{ID: "db_B", Name: "shop", Key: "b", Kit: file}
	if err := a.WriteKit(); err != nil {
		t.Fatal(err)
	}
	if err := a.WriteKit(); err != nil {
		t.Errorf("the same kit again: %v", err)
	}
	before, _ := os.ReadFile(file)
	if err := b.WriteKit(); err == nil {
		t.Error("another kit was accepted")
	}
	if after, _ := os.ReadFile(file); string(after) != string(before) {
		t.Error("the kit has changed")
	}
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("%v %v", info, err)
	}
}
