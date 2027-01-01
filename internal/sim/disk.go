package sim

import (
	"errors"
	"fmt"
	"slices"
	"sort"

	"github.com/msm31306/unbreakable-ledger/internal/disk"
)

// sectorSize is the unit a drive writes. A power cut can keep one sector of a
// write and lose the next, but never splits a single sector.
const sectorSize = 512

var (
	errCrashed    = errors.New("the server crashed")
	errSaveFailed = errors.New("the drive reported a failed save")
)

// Disk is a simulated disk. It keeps two versions of everything: what programs
// see, and what is really on the drive. Sync copies the first to the second,
// and a power cut throws the first away.
type Disk struct {
	random *random

	files map[string]*file // the folder as programs see it
	saved map[string]*file // the folder on the drive
	moves []func(map[string]*file)

	crashed    bool
	crashAfter int // crash when this many more operations have run; 0 is never
	failSaves  int // percentage of Sync calls that fail
	operations int
	boot       int // counts restarts, so files opened before a crash stop working
}

type file struct {
	seen  []byte
	drive []byte
	dirty map[int]bool // sectors that differ and are waiting for a Sync
}

var _ disk.Disk = (*Disk)(nil)

func newDisk(r *random) *Disk {
	return &Disk{random: r, files: map[string]*file{}, saved: map[string]*file{}}
}

// step counts one operation. It returns crash=true when this operation is the
// one that the crash interrupts.
func (d *Disk) step() (crash bool, err error) {
	if d.crashed {
		return false, errCrashed
	}
	d.operations++
	if d.crashAfter > 0 {
		d.crashAfter--
		if d.crashAfter == 0 {
			d.crashed = true
			return true, errCrashed
		}
	}
	return false, nil
}

// changeFolder runs a change on the folder that programs see, and remembers it
// until SyncDir.
func (d *Disk) changeFolder(change func(map[string]*file)) {
	change(d.files)
	d.moves = append(d.moves, change)
}

func (d *Disk) Create(name string) (disk.File, error) {
	if _, err := d.step(); err != nil {
		return nil, err
	}
	f := &file{dirty: map[int]bool{}}
	d.changeFolder(func(folder map[string]*file) { folder[name] = f })
	return &handle{d, f, d.boot}, nil
}

func (d *Disk) Open(name string) (disk.File, error) {
	if _, err := d.step(); err != nil {
		return nil, err
	}
	f := d.files[name]
	if f == nil {
		return nil, fmt.Errorf("no file called %s", name)
	}
	return &handle{d, f, d.boot}, nil
}

func (d *Disk) Rename(from, to string) error {
	if _, err := d.step(); err != nil {
		return err
	}
	f := d.files[from]
	if f == nil {
		return fmt.Errorf("no file called %s", from)
	}
	d.changeFolder(func(folder map[string]*file) {
		delete(folder, from)
		folder[to] = f
	})
	return nil
}

func (d *Disk) Remove(name string) error {
	if _, err := d.step(); err != nil {
		return err
	}
	d.changeFolder(func(folder map[string]*file) { delete(folder, name) })
	return nil
}

func (d *Disk) List() ([]string, error) {
	if _, err := d.step(); err != nil {
		return nil, err
	}
	return names(d.files), nil
}

func (d *Disk) SyncDir() error {
	crash, err := d.step()
	if crash {
		d.saveMoves(d.random.between(0, len(d.moves)))
	}
	if err != nil {
		return err
	}
	d.saveMoves(len(d.moves))
	return nil
}

// saveMoves puts the first count folder changes on the drive. File systems
// save these in order, so a later change never survives without an earlier one.
func (d *Disk) saveMoves(count int) {
	for _, change := range d.moves[:count] {
		change(d.saved)
	}
	d.moves = d.moves[count:]
}

// powerCut loses everything that was not saved. Each waiting sector may or may
// not have reached the drive just before, which is how half-finished writes
// happen.
func (d *Disk) powerCut() {
	d.saveMoves(d.random.between(0, len(d.moves)))
	d.moves = nil
	d.files = map[string]*file{}
	for _, name := range names(d.saved) {
		f := d.saved[name]
		d.saveSome(f)
		f.seen = slices.Clone(f.drive)
		d.files[name] = f
	}
	d.restart()
}

// restart is what happens when only the program dies. The operating system is
// still running, so unsaved writes are still visible, and still not safe.
func (d *Disk) restart() {
	d.crashed = false
	d.crashAfter = 0
	d.boot++
}

// saveSome puts a random choice of the waiting sectors on the drive and forgets
// the others.
func (d *Disk) saveSome(f *file) {
	size := len(f.drive)
	if len(f.seen) != size && d.random.percent(50) {
		size = len(f.seen)
	}
	f.drive = resize(f.drive, size)
	for s := 0; s*sectorSize < len(f.seen); s++ {
		if f.dirty[s] && d.random.percent(50) {
			f.saveSector(s)
		}
	}
	clear(f.dirty)
}

func (f *file) saveSector(s int) {
	start, end := s*sectorSize, min((s+1)*sectorSize, len(f.seen), len(f.drive))
	if start < end {
		copy(f.drive[start:end], f.seen[start:end])
	}
}

// damage breaks one sector that holds data, and reports which. Real drives do
// this by decay, or by dropping a write they said was done.
func (d *Disk) damage() string {
	type place struct {
		name   string
		sector int
	}
	places := []place{}
	for _, name := range names(d.saved) {
		drive := d.saved[name].drive
		for s := 0; s*sectorSize < len(drive); s++ {
			if slices.ContainsFunc(sector(drive, s), func(b byte) bool { return b != 0 }) {
				places = append(places, place{name, s})
			}
		}
	}
	if len(places) == 0 {
		return ""
	}
	p := places[d.random.between(0, len(places)-1)]
	f := d.saved[p.name]
	what := "was wiped"
	if d.random.percent(50) {
		clear(sector(f.drive, p.sector))
	} else {
		what = "had one bit flipped"
		target := sector(f.drive, p.sector)
		target[d.random.between(0, len(target)-1)] ^= 1 << d.random.between(0, 7)
	}
	f.seen = slices.Clone(f.drive)
	return fmt.Sprintf("sector %d of %s %s", p.sector, p.name, what)
}

func sector(data []byte, s int) []byte {
	return data[s*sectorSize : min((s+1)*sectorSize, len(data))]
}

func names(folder map[string]*file) []string {
	list := []string{}
	for name := range folder {
		list = append(list, name)
	}
	sort.Strings(list)
	return list
}

func resize(data []byte, size int) []byte {
	if size <= len(data) {
		return data[:size:size]
	}
	return append(slices.Clone(data), make([]byte, size-len(data))...)
}

// handle is an open file. It stops working when the server restarts.
type handle struct {
	disk *Disk
	file *file
	boot int
}

func (h *handle) step() (crash bool, err error) {
	if h.boot != h.disk.boot {
		return false, errCrashed
	}
	return h.disk.step()
}

func (h *handle) ReadAll() ([]byte, error) {
	if _, err := h.step(); err != nil {
		return nil, err
	}
	return slices.Clone(h.file.seen), nil
}

func (h *handle) WriteAt(data []byte, offset int64) error {
	crash, err := h.step()
	if err != nil && !crash {
		return err
	}
	if crash { // only the first part was written
		data = data[:h.disk.random.between(0, len(data))]
	}
	if len(data) > 0 {
		f, start := h.file, int(offset)
		if end := start + len(data); end > len(f.seen) {
			f.seen = resize(f.seen, end)
		}
		copy(f.seen[start:], data)
		for s := start / sectorSize; s*sectorSize < start+len(data); s++ {
			f.dirty[s] = true
		}
	}
	return err
}

func (h *handle) Truncate(size int64) error {
	if _, err := h.step(); err != nil {
		return err
	}
	h.file.seen = resize(h.file.seen, int(size))
	return nil
}

func (h *handle) Sync() error {
	crash, err := h.step()
	if crash {
		h.disk.saveSome(h.file)
	}
	if err != nil {
		return err
	}
	if h.disk.random.percent(h.disk.failSaves) {
		// Like Linux: the unsaved data is no longer waiting to be written, so
		// calling Sync again would report success without saving it.
		h.disk.saveSome(h.file)
		return errSaveFailed
	}
	f := h.file
	f.drive = resize(f.drive, len(f.seen))
	for s := 0; s*sectorSize < len(f.seen); s++ {
		if f.dirty[s] {
			f.saveSector(s)
		}
	}
	clear(f.dirty)
	return nil
}

func (h *handle) Close() error { return nil }
