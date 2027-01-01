// Package disk is the only way the rest of the project touches files.
//
// There are two disks: the real one in this package, and a simulated one in
// package sim that can lose, tear and damage data.
package disk

// Disk is one flat folder of files.
//
// Two things about real disks shape this interface. Writes sit in memory until
// Sync returns, and a power cut throws them away. And the folder listing is
// saved separately from the files: a new, renamed or removed file is only
// certain after SyncDir returns.
type Disk interface {
	// Create makes an empty file, replacing any file with the same name.
	Create(name string) (File, error)
	Open(name string) (File, error)
	Rename(from, to string) error
	Remove(name string) error
	// List returns all file names in alphabetical order.
	List() ([]string, error)
	SyncDir() error
}

type File interface {
	ReadAll() ([]byte, error)
	WriteAt(data []byte, offset int64) error
	Truncate(size int64) error
	// Sync waits until everything written so far is on the drive itself.
	Sync() error
	Close() error
}
