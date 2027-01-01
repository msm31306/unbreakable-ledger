package node

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/msm31306/unbreakable-ledger/internal/disk"
	"github.com/msm31306/unbreakable-ledger/internal/ledger"
)

// These tests use the real disk. Crashes and damage are tested in package sim.

func openReal(t *testing.T, dir string, options Options) (*Node, func()) {
	t.Helper()
	d, err := disk.OpenReal(dir)
	if err != nil {
		t.Fatal(err)
	}
	n, err := Open(d, options)
	if err != nil {
		t.Fatal(err)
	}
	return n, func() {
		n.Close()
		d.Close()
	}
}

func deposit(id string) ledger.Command {
	return ledger.Command{Transfer: &ledger.Transfer{ID: id, From: "bank", To: "ana", Amount: 1}}
}

func TestReopenOnARealDisk(t *testing.T) {
	dir := t.TempDir()
	options := Options{SnapshotBytes: 300}
	n, done := openReal(t, dir, options)
	setup := []ledger.Command{
		{OpenAccount: &ledger.Account{ID: "bank", Currency: "USD", MayGoNegative: true}},
		{OpenAccount: &ledger.Account{ID: "ana", Currency: "USD"}},
	}
	if _, err := n.Submit(setup); err != nil {
		t.Fatal(err)
	}
	done()
	for i := range 40 {
		n, done := openReal(t, dir, options)
		if a, _ := n.Account("ana"); a.Balance != int64(i) {
			t.Fatalf("after %d restarts the balance is %d", i, a.Balance)
		}
		if _, err := n.Submit([]ledger.Command{deposit(fmt.Sprintf("p%d", i))}); err != nil {
			t.Fatal(err)
		}
		if err := n.Stopped(); err != nil {
			t.Fatal(err)
		}
		done()
	}
	files, _ := os.ReadDir(dir)
	if len(files) > 6 { // lock, marker, two snapshots, two logs
		t.Errorf("old files are not removed: %v", files)
	}
}

func TestInvalidCommandsAreNotSaved(t *testing.T) {
	n, done := openReal(t, t.TempDir(), Options{})
	defer done()
	answers, err := n.Submit([]ledger.Command{{}})
	if err != nil || answers[0] != ledger.Invalid || n.LastBlock() != 0 {
		t.Errorf("got %v, %v, %d blocks", answers, err, n.LastBlock())
	}
}

func TestMissingMarkerIsNotABlankDisk(t *testing.T) {
	dir := t.TempDir()
	n, done := openReal(t, dir, Options{})
	if _, err := n.Submit([]ledger.Command{deposit("p")}); err != nil {
		t.Fatal(err)
	}
	done()
	if err := os.Remove(filepath.Join(dir, markerFile)); err != nil {
		t.Fatal(err)
	}
	d, err := disk.OpenReal(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := Open(d, Options{}); !errors.Is(err, ErrDamaged) {
		t.Errorf("got %v", err)
	}
}

func TestOneServerPerFolder(t *testing.T) {
	dir := t.TempDir()
	_, done := openReal(t, dir, Options{})
	defer done()
	if d, err := disk.OpenReal(dir); err == nil {
		d.Close()
		t.Error("two servers opened the same folder")
	}
}
