// Package node keeps a ledger safe on one disk.
//
// The order of work for every group of commands is always the same: save them,
// record that they are saved, apply them, and only then answer. Nothing in this
// package starts a goroutine, reads a clock or uses randomness.
package node

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/msm31306/unbreakable-ledger/internal/disk"
	"github.com/msm31306/unbreakable-ledger/internal/ledger"
)

// Rules are the safety rules of this package. Each true value turns one OFF,
// so the zero value is the safe one. Only the simulator ever turns one off.
type Rules struct {
	ledger.Rules

	AnswerBeforeSaving bool // do not wait for the drive
	IgnoreFailedSaves  bool // carry on after the drive reports a failed save
	TrustUnconfirmed   bool // do not save unconfirmed blocks again after a restart
	IgnoreMarker       bool // treat all damage as a half-finished write
	SkipChecksums      bool // believe whatever the disk returns
	SkipFolderSync     bool // do not save the folder listing
}

// Options can be left empty.
type Options struct {
	// SnapshotBytes is how large the log must grow before the next snapshot.
	SnapshotBytes int64
	TurnOff       Rules
}

const defaultSnapshotBytes = 4 << 20

// ErrStopped means a save failed earlier. What is on the disk is no longer
// certain, so the node must be opened again before it can do anything.
var ErrStopped = errors.New("node stopped after a disk error")

// Node is one server's ledger and its files. It is not safe for use from
// several goroutines at once.
type Node struct {
	disk    disk.Disk
	options Options
	ledger  *ledger.Ledger
	marker  *marker

	log       disk.File
	logSize   int64  // where the next block goes in the log file
	lastBlock uint64 // number of the last block applied

	snapshotSize int64 // size of the newest snapshot
	sinceLast    int64 // bytes of log written since then
	stopped      error
}

// Submit saves and applies a group of commands. The answers are in the same
// order as the commands. If it returns an error, the commands may or may not
// have been saved: the customer should send them again with the same IDs.
func (n *Node) Submit(commands []ledger.Command) ([]ledger.Code, error) {
	if n.stopped != nil {
		return nil, ErrStopped
	}

	// Invalid commands get an answer but are never saved.
	valid := []ledger.Command{}
	for _, c := range commands {
		if ledger.Validate(c) == nil {
			valid = append(valid, c)
		}
	}
	if len(valid) > 0 {
		if err := n.save(valid); err != nil {
			n.stopped = err
			return nil, fmt.Errorf("saving block %d: %w", n.lastBlock+1, err)
		}
		n.lastBlock++
	}
	answers := make([]ledger.Code, len(commands))
	for i, c := range commands {
		answers[i] = n.ledger.Apply(c)
	}

	if n.sinceLast >= max(n.options.SnapshotBytes, n.snapshotSize) {
		if err := n.takeSnapshot(); err != nil {
			// The commands themselves are safe, so they still get their answers.
			n.stopped = err
		}
	}
	return answers, nil
}

// save puts one block in the log, then moves the marker.
func (n *Node) save(commands []ledger.Command) error {
	content, err := json.Marshal(commands)
	if err != nil {
		return err
	}
	number := n.lastBlock + 1
	data := encodeBlock(kindLog, number, content)
	if err := n.log.WriteAt(data, n.logSize); err != nil {
		return err
	}
	if err := syncFile(n.log, n.options.TurnOff); err != nil {
		return err
	}
	// The marker may only move after the log is safe. The other way round, a
	// crash in between would look like a lost payment.
	if err := n.marker.write(number, n.options.TurnOff); err != nil {
		return err
	}
	n.logSize += int64(len(data))
	n.sinceLast += int64(len(data))
	return nil
}

// Stopped returns the disk error that stopped this node, or nil.
func (n *Node) Stopped() error { return n.stopped }

// Account and Transfer only show saved data, because Submit saves before it
// applies.
func (n *Node) Account(id string) (ledger.Account, bool) { return n.ledger.Account(id) }
func (n *Node) Transfer(id string) (ledger.Record, bool) { return n.ledger.Record(id) }

// State returns a copy of the whole ledger.
func (n *Node) State() ledger.State { return n.ledger.State() }

// LastBlock is the number of the last block applied.
func (n *Node) LastBlock() uint64 { return n.lastBlock }

// Close releases the files. Everything confirmed is already saved.
func (n *Node) Close() {
	if n.log != nil {
		n.log.Close()
	}
	if n.marker != nil && n.marker.file != nil {
		n.marker.file.Close()
	}
	n.stopped = ErrStopped
}

func syncFile(f disk.File, off Rules) error {
	if off.AnswerBeforeSaving {
		return nil
	}
	if err := f.Sync(); err != nil && !off.IgnoreFailedSaves {
		return err
	}
	return nil
}

func syncDir(d disk.Disk, off Rules) error {
	if off.SkipFolderSync {
		return nil
	}
	return d.SyncDir()
}
