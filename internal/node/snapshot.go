package node

import (
	"fmt"
	"strings"

	"github.com/msm31306/unbreakable-ledger/internal/disk"
	"github.com/msm31306/unbreakable-ledger/internal/ledger"
)

// File names carry a block number. A snapshot holds the state after that block.
// A log file starts at that block and runs until the next log file begins.
const (
	snapshotPrefix = "snapshot-"
	logPrefix      = "log-"
	temporary      = ".tmp" // not finished; deleted at the next start
)

func fileName(prefix string, number uint64) string {
	return fmt.Sprintf("%s%020d", prefix, number) // padded, so names sort by number
}

// numbered returns the block numbers of all files with this prefix, smallest
// first.
func numbered(names []string, prefix string) []uint64 {
	numbers := []uint64{}
	for _, name := range names {
		rest, match := strings.CutPrefix(name, prefix)
		if !match || strings.HasSuffix(name, temporary) {
			continue
		}
		var number uint64
		if _, err := fmt.Sscanf(rest, "%d", &number); err == nil && fileName(prefix, number) == name {
			numbers = append(numbers, number)
		}
	}
	return numbers
}

// takeSnapshot saves the whole ledger and starts a new log file, so a restart
// does not have to replay the full history.
func (n *Node) takeSnapshot() error {
	off := n.options.TurnOff
	content, err := n.ledger.Encode()
	if err != nil {
		return err
	}
	data := encodeBlock(kindSnapshot, n.lastBlock, content)

	// Write under a temporary name and rename at the end. A crash at any point
	// leaves either no new snapshot or a complete one.
	name := fileName(snapshotPrefix, n.lastBlock)
	f, err := n.disk.Create(name + temporary)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.WriteAt(data, 0); err != nil {
		return err
	}
	if err := syncFile(f, off); err != nil {
		return err
	}
	if err := n.disk.Rename(name+temporary, name); err != nil {
		return err
	}
	newLog, err := n.disk.Create(fileName(logPrefix, n.lastBlock+1))
	if err != nil {
		return err
	}
	if err := syncDir(n.disk, off); err != nil {
		return err
	}

	n.log.Close()
	n.log, n.logSize = newLog, 0
	n.snapshotSize, n.sinceLast = int64(len(data)), 0
	return n.removeOldFiles()
}

// removeOldFiles keeps the two newest snapshots and every log file needed to
// continue from the older one. If the newest snapshot is damaged, the older one
// plus the log gives the same state.
func (n *Node) removeOldFiles() error {
	names, err := n.disk.List()
	if err != nil {
		return err
	}
	snapshots, logs := numbered(names, snapshotPrefix), numbered(names, logPrefix)
	if len(snapshots) < 2 {
		return nil // the fallback is the empty ledger plus the full log
	}
	fallback := snapshots[len(snapshots)-2]
	for _, s := range snapshots {
		if s < fallback {
			if err := n.disk.Remove(fileName(snapshotPrefix, s)); err != nil {
				return err
			}
		}
	}
	for i, first := range logs {
		if i+1 < len(logs) && logs[i+1] <= fallback+1 {
			if err := n.disk.Remove(fileName(logPrefix, first)); err != nil {
				return err
			}
		}
	}
	return syncDir(n.disk, n.options.TurnOff)
}

// readSnapshot returns no ledger and no error if the snapshot is damaged.
func readSnapshot(d disk.Disk, number uint64, off Rules) (*ledger.Ledger, int64, error) {
	f, err := d.Open(fileName(snapshotPrefix, number))
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	data, err := f.ReadAll()
	if err != nil {
		return nil, 0, err
	}
	b, ok := decodeBlock(kindSnapshot, data, off.SkipChecksums)
	if !ok || b.number != number {
		return nil, 0, nil
	}
	l, err := ledger.Decode(b.content, off.Rules)
	if err != nil {
		return nil, 0, nil
	}
	return l, b.size, nil
}
