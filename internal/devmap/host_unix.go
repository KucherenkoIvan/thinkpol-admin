//go:build unix

package devmap

import (
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
)

func lock(dir string) (io.Closer, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return nil, errors.Join(errLocked, f.Close())
	}
	return f, nil
}

func replace(from, to string) error { return os.Rename(from, to) }

// MakePrivate is for Windows, where files have the rights of their folder. Here each has a
// mode of its own.
func MakePrivate(string) error { return nil }

func checkPrivateDir(string) error { return nil }

// checkPrivate refuses a file others can read.
func checkPrivate(path string) error {
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	if perm := fi.Mode().Perm(); perm&0o077 != 0 {
		return fmt.Errorf("%s: mode %04o lets others read a private key; chmod 600 it", path, perm)
	}
	return nil
}

// syncDir makes a directory's new entries durable.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}
