package disk

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// lockName is never shown by List, so the rest of the code does not see it.
const lockName = "lock"

// Real stores files in a folder on this computer.
type Real struct {
	dir  string
	lock *os.File
}

// OpenReal opens a folder, creating it if needed. Only one process may use a
// folder at a time; two servers writing the same log would destroy it.
func OpenReal(dir string) (*Real, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(dir, lockName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(lock); err != nil {
		lock.Close()
		return nil, fmt.Errorf("cannot lock %s, another server may be using it: %w", dir, err)
	}
	return &Real{dir: dir, lock: lock}, nil
}

// Close lets another process use the folder.
func (d *Real) Close() error { return d.lock.Close() }

func (d *Real) Create(name string) (File, error) {
	return wrap(os.OpenFile(filepath.Join(d.dir, name), os.O_CREATE|os.O_TRUNC|os.O_RDWR, 0o600))
}

func (d *Real) Open(name string) (File, error) {
	return wrap(os.OpenFile(filepath.Join(d.dir, name), os.O_RDWR, 0o600))
}

func (d *Real) Rename(from, to string) error {
	return os.Rename(filepath.Join(d.dir, from), filepath.Join(d.dir, to))
}

func (d *Real) Remove(name string) error { return os.Remove(filepath.Join(d.dir, name)) }

func (d *Real) List() ([]string, error) {
	entries, err := os.ReadDir(d.dir) // already sorted by name
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, e := range entries {
		if e.Name() != lockName && !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

func (d *Real) SyncDir() error {
	f, err := os.Open(d.dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

type realFile struct{ f *os.File }

func wrap(f *os.File, err error) (File, error) {
	if err != nil {
		return nil, err
	}
	return realFile{f}, nil
}

func (r realFile) ReadAll() ([]byte, error) {
	if _, err := r.f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	return io.ReadAll(r.f)
}

func (r realFile) WriteAt(data []byte, offset int64) error {
	_, err := r.f.WriteAt(data, offset)
	return err
}

func (r realFile) Truncate(size int64) error { return r.f.Truncate(size) }

// Sync uses fsync on Linux. On macOS, Go uses F_FULLFSYNC, which also empties
// the drive's own memory; plain fsync there does not.
func (r realFile) Sync() error  { return r.f.Sync() }
func (r realFile) Close() error { return r.f.Close() }
