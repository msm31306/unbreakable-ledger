package sim

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"testing"

	"github.com/msm31306/unbreakable-ledger/internal/ledger"
	"github.com/msm31306/unbreakable-ledger/internal/node"
)

func TestManyDisasters(t *testing.T) {
	runs := 2000
	if testing.Short() {
		runs = 200
	}
	refused := 0
	RunMany(1, runs, runtime.NumCPU(), node.Rules{}, func(r Report) bool {
		if r.Problem != "" {
			t.Errorf("seed %d: %s", r.Seed, r.Problem)
		}
		if r.Refused {
			refused++
		}
		return true
	})
	if refused == 0 || refused > runs/2 {
		t.Errorf("the server refused to start in %d of %d runs", refused, runs)
	}
}

// If a rule could be removed without anything going wrong, then either the rule
// is useless or the simulator is blind.
func TestEveryRuleIsNeeded(t *testing.T) {
	for _, rule := range Rules() {
		t.Run(rule.Name, func(t *testing.T) {
			if rule.Off == (node.Rules{}) {
				t.Fatal("this rule turns nothing off")
			}
			caught := false
			RunMany(1, 2000, runtime.NumCPU(), rule.Off, func(r Report) bool {
				caught = r.Problem != ""
				if caught {
					t.Logf("seed %d: %s", r.Seed, r.Problem)
				}
				return !caught
			})
			if !caught {
				t.Error("nothing went wrong in 2000 runs without this rule")
			}
		})
	}
}

func TestSameSeedSameRun(t *testing.T) {
	for seed := range uint64(20) {
		var first, second bytes.Buffer
		a := Run(Config{Seed: seed, Log: &first})
		b := Run(Config{Seed: seed, Log: &second})
		if a != b || !bytes.Equal(first.Bytes(), second.Bytes()) {
			t.Errorf("seed %d gave two different runs", seed)
		}
	}
}

// These numbers were recorded once. They must come out the same on Linux, on
// macOS and in WebAssembly. They change when the simulator or the file format
// changes; then check the other tests and record them again.
func TestSameSeedSameRunOnEveryComputer(t *testing.T) {
	want := map[uint64]string{1: "0e7f2f509a12778b", 2: "afc61eb1913bb970", 3: "e23e777c74d987f2"}
	for seed := uint64(1); seed <= 3; seed++ {
		if got := fmt.Sprintf("%016x", Run(Config{Seed: seed}).Fingerprint); got != want[seed] {
			t.Errorf("seed %d: fingerprint %s, want %s", seed, got, want[seed])
		}
	}
}

// workload is a fixed list of groups of commands.
func workload() (groups [][]ledger.Command, c *checker) {
	c = newChecker()
	groups = append(groups, []ledger.Command{
		{OpenAccount: &ledger.Account{ID: bank, Currency: "USD", MayGoNegative: true}},
		{OpenAccount: &ledger.Account{ID: "ana", Currency: "USD"}},
		{OpenAccount: &ledger.Account{ID: "ben", Currency: "USD"}},
	})
	pay := func(id, from, to string, amount int64) ledger.Command {
		t := ledger.Transfer{ID: id, From: from, To: to, Amount: amount}
		c.asked[id] = t
		return ledger.Command{Transfer: &t}
	}
	for i := range 15 {
		groups = append(groups, []ledger.Command{
			pay(fmt.Sprintf("in-%d", i), bank, "ana", 50),
			pay(fmt.Sprintf("out-%d", i), "ana", "ben", int64(20+10*i)), // some are refused
		})
	}
	return groups, c
}

var smallSnapshots = node.Options{SnapshotBytes: 900}

// runWorkload opens the disk and sends every group, like a customer who never
// got an answer before. It returns the first error.
func runWorkload(d *Disk, groups [][]ledger.Command, c *checker) error {
	n, err := node.Open(d, smallSnapshots)
	if err != nil {
		return err
	}
	if err := c.check(n.State()); err != nil {
		return fmt.Errorf("after start: %w", err)
	}
	for _, group := range groups {
		answers, err := n.Submit(group)
		if err != nil {
			return err
		}
		for i, command := range group {
			if command.Transfer == nil {
				continue
			}
			if err := c.answered(*command.Transfer, answers[i]); err != nil {
				return err
			}
		}
		if n.Stopped() != nil {
			return n.Stopped()
		}
	}
	return c.check(n.State())
}

// TestCrashAtEveryStep cuts the run off at every single disk operation, and
// then again at every operation of the recovery that follows.
func TestCrashAtEveryStep(t *testing.T) {
	groups, c := workload()
	d := newDisk(newRandom(1))
	must(t, runWorkload(d, groups, c))
	steps := d.operations
	t.Logf("the workload takes %d disk operations", steps)

	crash := func(d *Disk, power bool) {
		if power {
			d.powerCut()
		} else {
			d.restart()
		}
	}
	for first := 1; first <= steps; first++ {
		for second := range 25 { // 0 is a recovery without a crash
			for kinds := range 4 {
				d := newDisk(newRandom(uint64(first*1000 + second*10 + kinds)))
				_, c := workload()
				d.crashAfter = first
				if err := runWorkload(d, groups, c); !errors.Is(err, errCrashed) {
					t.Fatalf("crash at step %d: got %v", first, err)
				}
				crash(d, kinds&1 == 0)
				if second > 0 {
					d.crashAfter = second
					if err := runWorkload(d, groups, c); err != nil && !errors.Is(err, errCrashed) {
						t.Fatalf("crash at step %d, then %d: %v", first, second, err)
					}
					crash(d, kinds&2 == 0)
				}
				if err := runWorkload(d, groups, c); err != nil {
					t.Fatalf("crash at step %d, then %d (kinds %d): %v", first, second, kinds, err)
				}
			}
		}
	}
}

// TestDamageToEveryByte flips one bit of every byte on the disk, one at a time.
// The server must either show exactly the right state or refuse to start.
func TestDamageToEveryByte(t *testing.T) {
	groups, c := workload()
	build := func() *Disk {
		d := newDisk(newRandom(1))
		_, c := workload()
		must(t, runWorkload(d, groups, c))
		d.powerCut()
		return d
	}
	n, err := node.Open(build(), smallSnapshots)
	must(t, err)
	want := n.State()
	must(t, c.check(want))

	refused, repaired := map[string]int{}, map[string]int{}
	clean := build()
	for _, name := range names(clean.saved) {
		for i := range clean.saved[name].drive {
			d := build()
			f := d.saved[name]
			f.drive[i] ^= 1 << (i % 8)
			f.seen = bytes.Clone(f.drive)
			n, err := node.Open(d, smallSnapshots)
			switch {
			case errors.Is(err, node.ErrDamaged):
				refused[name]++
			case err != nil:
				t.Fatalf("byte %d of %s: %v", i, name, err)
			case !reflect.DeepEqual(n.State(), want):
				t.Fatalf("byte %d of %s: the server started with a wrong state", i, name)
			default:
				repaired[name]++
			}
		}
	}
	t.Logf("repaired or harmless: %v", repaired)
	t.Logf("refused: %v", refused)
	// Everything except the newest log file has a second copy.
	files := names(clean.saved)
	newestLog := ""
	for _, name := range files {
		if name[:4] == "log-" {
			newestLog = name
		}
	}
	for name, count := range refused {
		if name != newestLog {
			t.Errorf("the server refused to start %d times over %s, which has a second copy", count, name)
		}
	}
	if refused[newestLog] == 0 {
		t.Error("damage to the newest log file was never noticed")
	}
}
