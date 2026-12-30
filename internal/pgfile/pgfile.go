// Package pgfile writes files for Postgres in its machine.
package pgfile

import (
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
)

func owner() (uid, gid int, err error) {
	u, err := user.Lookup("postgres")
	if err != nil {
		return 0, 0, err
	}
	uid, err1 := strconv.Atoi(u.Uid)
	gid, err2 := strconv.Atoi(u.Gid)
	return uid, gid, errors.Join(err1, err2)
}

// Folder makes a folder that only Postgres can read.
func Folder(name string) error {
	uid, gid, err := owner()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(name, 0o700); err != nil {
		return err
	}
	return os.Chown(name, uid, gid)
}

// Write replaces a file at once. Nobody but Postgres can ever read it.
func Write(name string, content []byte) error {
	uid, gid, err := owner()
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(name), ".new-*") // with mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(content)
	if err = errors.Join(err, f.Chown(uid, gid), f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), name); err != nil {
		return err
	}
	folder, err := os.Open(filepath.Dir(name))
	if err != nil {
		return err
	}
	defer folder.Close()
	return folder.Sync()
}
