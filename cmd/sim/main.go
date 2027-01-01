// Command sim runs the ledger through simulated disasters.
//
//	sim many  -runs 10000              run many seeds
//	sim run   -seed 42                 replay one seed and print every event
//	sim rules -runs 2000               turn off each safety rule and find the harm
//
// "many" and "run" accept -off with the name of a rule to turn off.
package main

import (
	"flag"
	"fmt"
	"os"
	"runtime"
	"time"

	"github.com/msm31306/unbreakable-ledger/internal/node"
	"github.com/msm31306/unbreakable-ledger/internal/sim"
)

func main() {
	if len(os.Args) < 2 {
		fail("usage: sim many | run | rules (add -h for options)")
	}
	command := os.Args[1]
	options := flag.NewFlagSet("sim "+command, flag.ExitOnError)
	seed := options.Uint64("seed", 1, "the seed to run, or the first one")
	runs := options.Int("runs", 2000, "how many seeds to run")
	off := options.String("off", "", "name of a safety rule to turn off")
	options.Parse(os.Args[2:])

	switch command {
	case "many":
		many(*seed, *runs, findRule(*off))
	case "run":
		one(*seed, findRule(*off))
	case "rules":
		rules(*seed, *runs)
	default:
		fail("unknown command " + command)
	}
}

func one(seed uint64, off node.Rules) {
	report := sim.Run(sim.Config{Seed: seed, TurnOff: off, Log: os.Stdout})
	fmt.Printf("\nseed %d: %s\nfingerprint %016x\n", seed, outcome(report), report.Fingerprint)
	if report.Problem != "" {
		os.Exit(1)
	}
}

func many(first uint64, runs int, off node.Rules) {
	start := time.Now()
	var total sim.Report
	problems, refused := 0, 0
	sim.RunMany(first, runs, runtime.NumCPU(), off, func(r sim.Report) bool {
		total.Payments += r.Payments
		total.PowerCuts += r.PowerCuts
		total.Crashes += r.Crashes
		total.FailedSaves += r.FailedSaves
		total.Damaged += r.Damaged
		if r.Refused {
			refused++
		}
		if r.Problem != "" {
			problems++
			if problems <= 5 {
				fmt.Printf("seed %d: %s\n", r.Seed, outcome(r))
			}
		}
		return true
	})
	fmt.Printf("runs with a broken promise   %d of %d\n", problems, runs)
	fmt.Printf("answers checked              %d\n", total.Payments)
	fmt.Printf("power cuts                   %d\n", total.PowerCuts)
	fmt.Printf("program crashes              %d\n", total.Crashes)
	fmt.Printf("failed saves                 %d\n", total.FailedSaves)
	fmt.Printf("damaged disk sectors         %d\n", total.Damaged)
	fmt.Printf("refused to start             %d, every time with a damaged disk\n", refused)
	fmt.Printf("time                         %.1f s\n", time.Since(start).Seconds())
	if problems > 0 {
		os.Exit(1)
	}
}

func rules(first uint64, runs int) {
	missed := 0
	for _, rule := range sim.Rules() {
		caught := 0
		var example sim.Report
		sim.RunMany(first, runs, runtime.NumCPU(), rule.Off, func(r sim.Report) bool {
			if r.Problem != "" {
				if caught == 0 {
					example = r
				}
				caught++
			}
			return true
		})
		fmt.Printf("%-20s caught in %d of %d runs\n", rule.Name, caught, runs)
		if caught == 0 {
			missed++
			continue
		}
		fmt.Printf("%-20s seed %d: %s\n", "", example.Seed, example.Problem)
	}
	if missed > 0 {
		fail(fmt.Sprintf("%d rules can be removed without the simulator noticing", missed))
	}
}

func findRule(name string) node.Rules {
	if name == "" {
		return node.Rules{}
	}
	for _, r := range sim.Rules() {
		if r.Name == name {
			return r.Off
		}
	}
	fail("no rule called " + name)
	return node.Rules{}
}

func outcome(r sim.Report) string {
	switch {
	case r.Problem != "":
		return "PROBLEM: " + r.Problem
	case r.Refused:
		return "the server refused to start on a damaged disk, and showed no wrong balance"
	default:
		return fmt.Sprintf("all %d answers still hold after %d restarts", r.Payments, r.Restarts)
	}
}

func fail(message string) {
	fmt.Fprintln(os.Stderr, message)
	os.Exit(2)
}
