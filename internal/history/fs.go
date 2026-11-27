// SPDX-License-Identifier: GPL-2.0-or-later

package history

import (
	"os"
	"syscall"
)

// FS is the slice of the file system the store needs; tests inject faults.
type FS interface {
	ReadFile(name string) ([]byte, error)
	WriteFile(name string, data []byte, perm os.FileMode) error
	Rename(oldpath, newpath string) error
	MkdirAll(path string, perm os.FileMode) error
}

// remover is optionally implemented by an FS; the store uses it to delete a
// temp file after a failed rename.
type remover interface {
	Remove(name string) error
}

// handle is the part of *os.File that writeVia uses.
type handle interface {
	Chmod(mode os.FileMode) error
	Write(p []byte) (int, error)
	Sync() error
	Close() error
}

// osFS is the real file system.
type osFS struct{}

func (osFS) ReadFile(name string) ([]byte, error) {
	return os.ReadFile(name) //nolint:gosec // path is chosen by the store's owner, not external input
}

// WriteFile creates or truncates name without following a final symlink, then
// forces perm (os.WriteFile applies the mode only on creation), writes, and
// fsyncs so a rename afterwards is durable.
func (osFS) WriteFile(name string, data []byte, perm os.FileMode) error {
	return writeVia(func() (handle, error) {
		return os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|syscall.O_NOFOLLOW, perm) //nolint:gosec // path is chosen by the store's owner, not external input
	}, data, perm)
}

func writeVia(open func() (handle, error), data []byte, perm os.FileMode) error {
	f, err := open()
	if err != nil {
		return err
	}

	if err := f.Chmod(perm); err != nil {
		_ = f.Close()

		return err
	}

	if _, err := f.Write(data); err != nil {
		_ = f.Close()

		return err
	}

	if err := f.Sync(); err != nil {
		_ = f.Close()

		return err
	}

	return f.Close()
}

func (osFS) Rename(oldpath, newpath string) error { return os.Rename(oldpath, newpath) }

func (osFS) MkdirAll(path string, perm os.FileMode) error { return os.MkdirAll(path, perm) }

func (osFS) Remove(name string) error { return os.Remove(name) }
