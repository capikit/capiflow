//go:build unix

package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// giveToFolder makes a new, empty database file that belongs to whoever owns
// its folder. A command that root runs before the server ever started would
// otherwise leave a file that the server, which is not root, cannot open.
// SQLite gives the files beside it the same owner.
func giveToFolder(path string) error {
	if os.Geteuid() != 0 {
		return nil
	}
	return newFileLike(path, os.Chown)
}

func newFileLike(path string, chown func(string, int, int) error) error {
	fi, err := os.Stat(filepath.Dir(path))
	if err != nil {
		return err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
	if errors.Is(err, fs.ErrExist) {
		return nil // it has an owner already
	}
	if err != nil {
		return err
	}
	f.Close()
	return chown(path, int(st.Uid), int(st.Gid))
}
