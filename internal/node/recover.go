package node

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/msm31306/unbreakable-ledger/internal/disk"
	"github.com/msm31306/unbreakable-ledger/internal/ledger"
)

// ErrDamaged means a payment that may have been confirmed cannot be read any
// more. The node refuses to start, because starting would mean showing wrong
// balances as if nothing had happened.
var ErrDamaged = errors.New("confirmed data is damaged")

// Open loads the ledger from a disk, or starts an empty one on a blank disk.
//
// A crash can leave a half-finished block at the end of the log, and a bad disk
// can damage a block anywhere. Both look the same: a block that does not match
// its checksum. The marker tells them apart. If every block up to the marker is
// readable, whatever is broken after it was never confirmed to anyone and can
// be cut off. If not, a confirmed payment is missing and the node stops.
func Open(d disk.Disk, options Options) (*Node, error) {
	if options.SnapshotBytes == 0 {
		options.SnapshotBytes = defaultSnapshotBytes
	}
	n := &Node{disk: d, options: options}
	if err := n.open(); err != nil {
		n.Close()
		return nil, err
	}
	return n, nil
}

func (n *Node) open() error {
	off := n.options.TurnOff
	names, err := n.prepareFiles()
	if err != nil {
		return err
	}
	m, found, err := openMarker(n.disk, off)
	if err != nil {
		return err
	}
	n.marker = m
	if !found && !off.IgnoreMarker {
		return fmt.Errorf("%w: neither copy of the marker is readable", ErrDamaged)
	}

	damagedSnapshots, readError := n.loadSnapshot(names)
	unconfirmed, err := n.replay(names)
	if err != nil {
		return err
	}
	missing := n.lastBlock < m.number && !off.IgnoreMarker
	if missing || n.log == nil {
		if readError != nil {
			return readError // the data may be fine, and only reading it failed
		}
		return fmt.Errorf("%w: block %d cannot be read, and blocks up to %d were confirmed",
			ErrDamaged, n.lastBlock+1, m.number)
	}
	if err := n.repairEnd(unconfirmed); err != nil {
		return err
	}
	// Nothing was lost without these, and keeping them would make them look
	// like a usable fallback later.
	for _, number := range damagedSnapshots {
		if err := n.disk.Remove(fileName(snapshotPrefix, number)); err != nil {
			return err
		}
	}
	return nil
}

// prepareFiles sets up a blank disk, and removes files that a crash left
// unfinished. It returns the names of all files.
func (n *Node) prepareFiles() ([]string, error) {
	off := n.options.TurnOff
	names, err := n.disk.List()
	if err != nil {
		return nil, err
	}
	hasMarker := false
	for _, name := range names {
		if name == markerFile {
			hasMarker = true
		}
		if strings.HasSuffix(name, temporary) {
			if err := n.disk.Remove(name); err != nil {
				return nil, err
			}
		}
	}
	if !hasMarker {
		// The marker is the last file created on a blank disk, so without one
		// nothing was ever confirmed. Any other content means someone deleted
		// the marker, and guessing would be dangerous.
		if err := n.checkBlank(names); err != nil {
			return nil, err
		}
		f, err := n.disk.Create(fileName(logPrefix, 1))
		if err != nil {
			return nil, err
		}
		f.Close()
		if err := createMarker(n.disk, off); err != nil {
			return nil, err
		}
	}
	// A file created just before a crash may be visible now and still be lost in
	// the next power cut, so save the listing before relying on it.
	if err := syncDir(n.disk, off); err != nil {
		return nil, err
	}
	return n.disk.List()
}

func (n *Node) checkBlank(names []string) error {
	if len(numbered(names, snapshotPrefix)) > 0 {
		return fmt.Errorf("%w: there are snapshots but no marker file", ErrDamaged)
	}
	for _, first := range numbered(names, logPrefix) {
		f, err := n.disk.Open(fileName(logPrefix, first))
		if err != nil {
			return err
		}
		data, err := f.ReadAll()
		f.Close()
		if err != nil {
			return err
		}
		if len(data) > 0 && !n.options.TurnOff.IgnoreMarker {
			return fmt.Errorf("%w: there is a log but no marker file", ErrDamaged)
		}
	}
	return nil
}

// loadSnapshot starts from the newest snapshot that can be used, or from an
// empty ledger. It returns the damaged ones it passed over, and the last error
// from reading one.
func (n *Node) loadSnapshot(names []string) (damaged []uint64, readError error) {
	snapshots := numbered(names, snapshotPrefix)
	for i := len(snapshots) - 1; i >= 0; i-- {
		l, size, err := readSnapshot(n.disk, snapshots[i], n.options.TurnOff)
		if err != nil {
			readError = err
			continue
		}
		if l == nil {
			damaged = append(damaged, snapshots[i])
			continue
		}
		n.ledger, n.lastBlock, n.snapshotSize = l, snapshots[i], size
		return damaged, readError
	}
	n.ledger = ledger.New(n.options.TurnOff.Rules)
	return damaged, readError
}

// savedBlock remembers where an unconfirmed block is in the current log file.
type savedBlock struct {
	offset int64
	data   []byte
}

// replay applies every readable block after the snapshot and stops at the first
// one that is missing or damaged. It leaves the last log file open, and returns
// the blocks in it that are newer than the marker.
func (n *Node) replay(names []string) ([]savedBlock, error) {
	logs := numbered(names, logPrefix)
	if len(logs) == 0 {
		return nil, fmt.Errorf("%w: there is no log file", ErrDamaged)
	}
	// Start at the last log file that begins early enough.
	start := 0
	for i, first := range logs {
		if first <= n.lastBlock+1 {
			start = i
		}
	}

	var unconfirmed []savedBlock
	for _, first := range logs[start:] {
		if first > n.lastBlock+1 {
			break // blocks are missing in between; the marker check decides
		}
		f, err := n.disk.Open(fileName(logPrefix, first))
		if err != nil {
			return nil, err
		}
		if n.log != nil {
			n.log.Close()
		}
		n.log, n.logSize = f, 0
		unconfirmed = nil // a new log file only starts once the old one is saved

		data, err := f.ReadAll()
		if err != nil {
			return nil, err
		}
		for expected := first; ; expected++ {
			b, ok := decodeBlock(kindLog, data[n.logSize:], n.options.TurnOff.SkipChecksums)
			if !ok || b.number != expected {
				break
			}
			if expected > n.lastBlock { // older ones are already in the snapshot
				var commands []ledger.Command
				if err := json.Unmarshal(b.content, &commands); err != nil {
					return nil, fmt.Errorf("%w: block %d has unreadable content: %v", ErrDamaged, expected, err)
				}
				for _, c := range commands {
					n.ledger.Apply(c)
				}
				n.lastBlock = expected
				n.sinceLast += b.size
			}
			if b.number > n.marker.number {
				unconfirmed = append(unconfirmed, savedBlock{n.logSize, data[n.logSize : n.logSize+b.size]})
			}
			n.logSize += b.size
		}
	}
	return unconfirmed, nil
}

// repairEnd makes the end of the log safe to continue from.
func (n *Node) repairEnd(unconfirmed []savedBlock) error {
	off := n.options.TurnOff
	// Cut off a half-finished block, if there is one.
	if err := n.log.Truncate(n.logSize); err != nil {
		return err
	}
	// A block past the marker was read, but that does not mean it is on the
	// drive: after a failed save or a program crash, the system may be showing
	// us its copy in memory. Write it again so that Sync really saves it.
	if !off.TrustUnconfirmed {
		for _, b := range unconfirmed {
			if err := n.log.WriteAt(b.data, b.offset); err != nil {
				return err
			}
		}
	}
	if err := syncFile(n.log, off); err != nil {
		return err
	}
	return n.marker.writeBoth(n.lastBlock, off)
}
