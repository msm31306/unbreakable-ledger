package sim

import "github.com/msm31306/unbreakable-ledger/internal/node"

// Rule is one safety rule that can be turned off to see what it prevents.
type Rule struct {
	Name    string
	Does    string
	Without string // what goes wrong when it is off
	Off     node.Rules
}

// Rules lists every safety rule.
func Rules() []Rule {
	rules := []Rule{
		{Name: "save-first", Does: "wait until the drive has saved a payment before answering",
			Without: "a power cut erases payments that customers were told about"},
		{Name: "remember-ids", Does: "recognise a payment that was already processed",
			Without: "a customer whose app retries is charged twice"},
		{Name: "remember-refusals", Does: "keep a refused payment refused",
			Without: "a late copy of a refused payment goes through"},
		{Name: "stop-on-failed-save", Does: "stop when the drive reports a failed save",
			Without: "payments are confirmed on top of a hole in the log"},
		{Name: "save-again", Does: "save unconfirmed blocks again after a restart",
			Without: "a payment that was only in memory is trusted, and then lost"},
		{Name: "check-marker", Does: "compare the log with the marker at startup",
			Without: "damage is mistaken for a half-finished write, and good payments are cut off"},
		{Name: "check-checksums", Does: "check that data read from disk is what was written",
			Without: "damaged data is read as if it were correct"},
		{Name: "save-folder", Does: "save the folder listing after creating a file",
			Without: "a power cut makes a whole file disappear"},
	}
	for i := range rules {
		off := &rules[i].Off
		switch rules[i].Name {
		case "save-first":
			off.AnswerBeforeSaving = true
		case "remember-ids":
			off.ForgetTransferIDs = true
		case "remember-refusals":
			off.ForgetRejections = true
		case "stop-on-failed-save":
			off.IgnoreFailedSaves = true
		case "save-again":
			off.TrustUnconfirmed = true
		case "check-marker":
			off.IgnoreMarker = true
		case "check-checksums":
			off.SkipChecksums = true
		case "save-folder":
			off.SkipFolderSync = true
		}
	}
	return rules
}

// RunMany runs seeds first, first+1 and so on. It calls each with every report
// in order of seed, and stops early if each returns false.
func RunMany(first uint64, count, workers int, off node.Rules, each func(Report) bool) {
	type slot chan Report
	slots := make(chan slot, workers)
	stop := make(chan struct{})
	go func() {
		defer close(slots)
		for i := range count {
			s := make(slot, 1)
			select {
			case slots <- s: // waits while enough runs are in progress
			case <-stop:
				return
			}
			go func() { s <- Run(Config{Seed: first + uint64(i), TurnOff: off}) }()
		}
	}()
	defer close(stop)
	for s := range slots {
		if !each(<-s) {
			return
		}
	}
}
