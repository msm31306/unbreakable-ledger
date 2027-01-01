// Package sim runs the real ledger inside a made-up world where the network
// loses messages, the power fails and the disk breaks.
//
// Every random choice comes from one seed, and time is only a counter. So a
// seed is a complete description of a disaster: running it again repeats every
// message, crash and damaged byte.
package sim

import (
	"errors"
	"fmt"
	"hash/fnv"
	"io"

	"github.com/msm31306/unbreakable-ledger/internal/ledger"
	"github.com/msm31306/unbreakable-ledger/internal/node"
)

const (
	troubleTicks = 2_000 // how long faults keep happening
	calmTicks    = 4_000 // how long the system then has to finish all requests
)

// Config describes one run.
type Config struct {
	Seed    uint64
	TurnOff node.Rules
	Log     io.Writer // receives one line per event; may be nil
}

// Report is the result of one run.
type Report struct {
	Seed    uint64
	Problem string // what went wrong, or empty
	Refused bool   // the server refused to start because its disk was damaged

	Ticks       int
	Payments    int // answers that reached a customer
	PowerCuts   int
	Crashes     int // the program died and the computer kept running
	FailedSaves int
	Damaged     int // disk sectors
	Restarts    int
	Fingerprint uint64 // of the full event log
}

// faults is how bad this run is. Each run picks its own mix, because some bugs
// only show when one kind of trouble is rare and another is common.
type faults struct {
	lose, repeat, delay int // percentage of messages
	crash               int // chance per 1,000 ticks
	failSave            int // percentage of saves
	damage              int // percentage of power cuts
}

// message is a request or an answer on its way.
type message struct {
	customer int
	number   int
	command  *ledger.Command // set on requests
	answer   ledger.Code     // set on answers
}

type world struct {
	config  Config
	random  *random
	faults  faults
	tick    int
	report  Report
	log     io.Writer
	problem error

	customers []*customer
	checker   *checker
	mail      map[int][]message // by the tick in which they arrive

	disk      *Disk
	node      *node.Node // nil while the server is down
	startAt   int        // when a stopped server comes back
	powerFail bool       // whether the coming crash is a power cut
	// A second sector may only break after the server has started and repaired
	// what it could. Nothing on one disk can survive unlimited damage.
	mayDamage bool
}

// Run simulates one seed from start to end.
func Run(config Config) Report {
	r := newRandom(config.Seed)
	fingerprint := fnv.New64a()
	w := &world{
		config:    config,
		random:    r,
		checker:   newChecker(),
		mail:      map[int][]message{},
		disk:      newDisk(r),
		log:       fingerprint,
		mayDamage: true,
		report:    Report{Seed: config.Seed},
	}
	if config.Log != nil {
		w.log = io.MultiWriter(fingerprint, config.Log)
	}
	w.setUp()
	for w.problem == nil && !w.report.Refused && !w.finished() {
		w.step()
	}
	w.report.Ticks = w.tick
	if w.problem != nil {
		w.report.Problem = w.problem.Error()
		w.event("PROBLEM: %s", w.problem)
	}
	w.report.Fingerprint = fingerprint.Sum64()
	return w.report
}

func (w *world) setUp() {
	pick := func(choices ...int) int { return choices[w.random.between(0, len(choices)-1)] }
	w.faults = faults{
		lose:     pick(0, 5, 20),
		repeat:   pick(0, 10, 30),
		delay:    pick(0, 5, 20),
		crash:    pick(2, 10, 30),
		failSave: pick(0, 0, 1, 3),
		damage:   pick(0, 0, 10, 50),
	}
	w.disk.failSaves = w.faults.failSave
	for i := range w.random.between(2, 6) {
		w.customers = append(w.customers, &customer{id: fmt.Sprintf("customer-%d", i+1), left: 30})
	}
}

// finished is true once the trouble is over and every customer is done.
func (w *world) finished() bool {
	if w.tick <= troubleTicks || w.node == nil {
		return false
	}
	for _, c := range w.customers {
		if c.waiting || c.left > 0 {
			return false
		}
	}
	w.check()
	return true
}

func (w *world) step() {
	w.tick++
	switch {
	case w.tick == troubleTicks:
		w.event("the trouble ends; everything must now finish")
		w.faults = faults{}
		w.disk.failSaves = 0
		w.disk.crashAfter = 0
	case w.tick > troubleTicks+calmTicks:
		w.problem = errors.New("some customers never got an answer")
		return
	case w.disk.crashAfter == 0 && w.random.between(1, 1000) <= w.faults.crash:
		// The crash comes in the middle of a later disk operation, because that
		// is where crashes hurt.
		w.disk.crashAfter = w.random.between(1, 20)
		w.powerFail = w.random.percent(60)
	}
	if w.node == nil && w.tick >= w.startAt {
		w.startServer()
	}
	w.deliver()
	w.customersAct()
	if w.tick%50 == 0 {
		w.check()
	}
}

func (w *world) startServer() {
	w.report.Restarts++
	n, err := node.Open(w.disk, node.Options{
		SnapshotBytes: 2_000, // far smaller than normal, so that snapshots happen often
		TurnOff:       w.config.TurnOff,
	})
	switch {
	case errors.Is(err, node.ErrDamaged):
		if w.report.Damaged == 0 {
			w.problem = fmt.Errorf("nothing damaged the disk, and still %w", err)
			return
		}
		w.event("the server refuses to start: %v", err)
		w.report.Refused = true
	case err != nil:
		w.event("the server fails to start: %v", err)
		w.serverDown()
	default:
		w.event("the server is up with %d blocks", n.LastBlock())
		w.node = n
		w.mayDamage = true
		w.check()
	}
}

// serverDown works out what the crash did to the disk.
func (w *world) serverDown() {
	w.node = nil
	w.startAt = w.tick + w.random.between(1, 60)
	if !w.disk.crashed {
		// A failed save stops only the program, or is followed by a power cut.
		w.report.FailedSaves++
		w.powerFail = w.random.percent(30)
	}
	if !w.powerFail {
		w.report.Crashes++
		w.event("the program crashes")
		w.disk.restart()
		return
	}
	w.report.PowerCuts++
	w.event("the power fails")
	w.disk.powerCut()
	if w.mayDamage && w.random.percent(w.faults.damage) {
		if what := w.disk.damage(); what != "" {
			w.event("the disk is damaged: %s", what)
			w.report.Damaged++
			w.mayDamage = false
		}
	}
}

// deliver hands over the messages that arrive in this tick. Requests that
// arrive together are saved together.
func (w *world) deliver() {
	arrived := w.mail[w.tick]
	delete(w.mail, w.tick)
	requests := []message{}
	for _, m := range arrived {
		if m.command != nil {
			requests = append(requests, m)
			continue
		}
		c := w.customers[m.customer]
		if err := c.receive(w, m.number, m.answer); err != nil && w.problem == nil {
			w.problem = err
		}
	}
	if w.node == nil || len(requests) == 0 {
		return // nobody is there to read the requests
	}
	commands := []ledger.Command{}
	for _, m := range requests {
		commands = append(commands, *m.command)
	}
	answers, err := w.node.Submit(commands)
	if err != nil {
		w.event("the server stops: %v", err)
		w.serverDown()
		return
	}
	for i, m := range requests {
		w.event("%s request %d: %s is %s", w.customers[m.customer].id, m.number, describe(*m.command), answers[i])
		w.send(message{customer: m.customer, number: m.number, answer: answers[i]})
	}
	if err := w.node.Stopped(); err != nil {
		w.event("the server stops after answering: %v", err)
		w.serverDown()
	}
}

func (w *world) customersAct() {
	for i, c := range w.customers {
		switch {
		case !c.waiting && c.left > 0 && w.random.percent(20):
			c.nextRequest(w)
		case c.waiting && w.tick-c.sentAt >= patience:
			// no answer: send the same request again
		default:
			continue
		}
		c.sentAt = w.tick
		command := c.command
		w.send(message{customer: i, number: c.number, command: &command})
	}
}

// send puts a message on the network, which may lose, repeat or delay it.
func (w *world) send(m message) {
	copies := 1
	if w.random.percent(w.faults.repeat) {
		copies = 2
	}
	for range copies {
		if w.random.percent(w.faults.lose) {
			continue
		}
		wait := w.random.between(1, 5)
		if w.random.percent(w.faults.delay) {
			wait = w.random.between(20, 400)
		}
		w.mail[w.tick+wait] = append(w.mail[w.tick+wait], m)
	}
}

func (w *world) check() {
	if w.node == nil || w.problem != nil {
		return
	}
	w.report.Payments = len(w.checker.told)
	w.problem = w.checker.check(w.node.State())
}

func (w *world) event(format string, values ...any) {
	fmt.Fprintf(w.log, "%5d  %s\n", w.tick, fmt.Sprintf(format, values...))
}

func describe(c ledger.Command) string {
	if c.OpenAccount != nil {
		return "open account " + c.OpenAccount.ID
	}
	t := c.Transfer
	return fmt.Sprintf("pay %d from %s to %s (%s)", t.Amount, t.From, t.To, t.ID)
}
