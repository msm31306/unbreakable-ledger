package sim

import (
	"bytes"
	"errors"
	"testing"

	"github.com/msm31306/unbreakable-ledger/internal/disk"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func newFile(t *testing.T, d *Disk, name string) disk.File {
	t.Helper()
	f, err := d.Create(name)
	must(t, err)
	must(t, d.SyncDir())
	return f
}

func contents(t *testing.T, d *Disk, name string) []byte {
	t.Helper()
	f, err := d.Open(name)
	must(t, err)
	data, err := f.ReadAll()
	must(t, err)
	return data
}

func TestSavedDataSurvivesAPowerCut(t *testing.T) {
	data := bytes.Repeat([]byte("x"), 3000)
	for seed := range uint64(100) {
		d := newDisk(newRandom(seed))
		f := newFile(t, d, "f")
		must(t, f.WriteAt(data, 0))
		must(t, f.Sync())
		must(t, f.WriteAt([]byte("unsaved"), 3000))
		d.powerCut()
		if got := contents(t, d, "f"); !bytes.Equal(got[:3000], data) {
			t.Fatalf("seed %d: saved data was lost", seed)
		}
		if _, err := f.ReadAll(); !errors.Is(err, errCrashed) {
			t.Fatal("a file opened before the crash still works")
		}
	}
}

// Unsaved data must sometimes survive, sometimes vanish and sometimes be torn.
// A simulated disk that is too kind would hide bugs.
func TestUnsavedDataIsUnreliable(t *testing.T) {
	data := bytes.Repeat([]byte("x"), 1024)
	all, none, torn := 0, 0, 0
	for seed := range uint64(200) {
		d := newDisk(newRandom(seed))
		must(t, newFile(t, d, "f").WriteAt(data, 0))
		d.powerCut()
		switch bytes.Count(contents(t, d, "f"), []byte("x")) {
		case 0:
			none++
		case 1024:
			all++
		default:
			torn++
		}
	}
	if all == 0 || none == 0 || torn == 0 {
		t.Errorf("kept %d, lost %d, torn %d", all, none, torn)
	}
}

func TestProgramCrashKeepsUnsavedDataVisible(t *testing.T) {
	d := newDisk(newRandom(1))
	must(t, newFile(t, d, "f").WriteAt([]byte("hello"), 0))
	d.restart()
	if got := contents(t, d, "f"); string(got) != "hello" {
		t.Errorf("got %q", got)
	}
}

// After a failed save, the next one reports success without saving the old data.
func TestFailedSaveLies(t *testing.T) {
	lost := 0
	for seed := range uint64(50) {
		d := newDisk(newRandom(seed))
		f := newFile(t, d, "f")
		must(t, f.WriteAt([]byte("hello"), 0))
		d.failSaves = 100
		if err := f.Sync(); !errors.Is(err, errSaveFailed) {
			t.Fatalf("got %v", err)
		}
		d.failSaves = 0
		must(t, f.Sync())
		if string(contents(t, d, "f")) != "hello" {
			t.Fatal("programs should still see the data")
		}
		d.powerCut()
		if string(contents(t, d, "f")) != "hello" {
			lost++
		}
	}
	if lost == 0 {
		t.Error("the data was never lost")
	}
}

func TestNewFileNeedsSyncDir(t *testing.T) {
	lost := 0
	for seed := range uint64(50) {
		d := newDisk(newRandom(seed))
		f, err := d.Create("f")
		must(t, err)
		must(t, f.Sync())
		d.powerCut()
		if len(d.files) == 0 {
			lost++
		}
	}
	if lost == 0 || lost == 50 {
		t.Errorf("the new file was lost %d of 50 times", lost)
	}
}
