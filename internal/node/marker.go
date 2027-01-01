package node

import "github.com/msm31306/unbreakable-ledger/internal/disk"

const markerFile = "marker"

// The marker file has two places for a number, far enough apart that damage to
// one disk sector cannot hit both. Each write goes over the older number, so
// the newer one survives if that write goes wrong.
const markerGap = 4096

// marker is a promise: every block up to this number may already have been
// confirmed to a customer, so losing one of them is losing a payment.
type marker struct {
	file   disk.File
	number uint64
	next   int64 // place of the older number, which the next write replaces
}

// createMarker makes the first marker under a temporary name, so that a file
// called "marker" is always complete.
func createMarker(d disk.Disk, off Rules) error {
	f, err := d.Create(markerFile + temporary)
	if err != nil {
		return err
	}
	defer f.Close()
	m := marker{file: f}
	if err := m.writeBoth(0, off); err != nil {
		return err
	}
	if err := d.Rename(markerFile+temporary, markerFile); err != nil {
		return err
	}
	return syncDir(d, off)
}

// openMarker returns false if neither place holds a good number.
func openMarker(d disk.Disk, off Rules) (*marker, bool, error) {
	f, err := d.Open(markerFile)
	if err != nil {
		return nil, false, err
	}
	data, err := f.ReadAll()
	if err != nil {
		return nil, false, err
	}
	m := &marker{file: f}
	found := false
	for place := int64(0); place < 2; place++ {
		start := min(place*markerGap, int64(len(data)))
		b, ok := decodeBlock(kindMarker, data[start:], off.SkipChecksums)
		if ok && (!found || b.number > m.number) {
			m.number = b.number
			m.next = 1 - place
			found = true
		}
	}
	return m, found, nil
}

func (m *marker) write(number uint64, off Rules) error {
	if err := m.file.WriteAt(encodeBlock(kindMarker, number, nil), m.next*markerGap); err != nil {
		return err
	}
	if err := syncFile(m.file, off); err != nil {
		return err
	}
	m.number = number
	m.next = 1 - m.next
	return nil
}

// writeBoth fills both places, which also repairs a damaged one.
func (m *marker) writeBoth(number uint64, off Rules) error {
	if err := m.write(number, off); err != nil {
		return err
	}
	return m.write(number, off)
}
