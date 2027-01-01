package sim

import (
	"fmt"

	"github.com/msm31306/unbreakable-ledger/internal/ledger"
)

// bank is the account that stands for the outside world.
const bank = "bank"

// patience is how many ticks a customer waits before sending a request again.
const patience = 30

// customer sends one request at a time and repeats it until it gets an answer,
// like a phone app on a bad connection.
type customer struct {
	id      string
	number  int // of the current request
	command ledger.Command
	waiting bool
	sentAt  int
	left    int // requests still to make

	opened   int // accounts opened so far: first the bank, then their own
	previous ledger.Transfer
}

// nextRequest chooses what the customer does next.
func (c *customer) nextRequest(w *world) {
	c.number++
	c.waiting = true
	switch c.opened {
	case 0:
		// Every customer tries to open the bank. Only the first one does.
		c.command = ledger.Command{OpenAccount: &ledger.Account{ID: bank, Currency: "USD", MayGoNegative: true}}
		return
	case 1:
		c.command = ledger.Command{OpenAccount: &ledger.Account{ID: c.id, Currency: "USD"}}
		return
	}
	c.left--
	t := ledger.Transfer{
		ID:     fmt.Sprintf("%s-pay-%d", c.id, c.number),
		From:   c.id,
		To:     w.customers[w.random.between(0, len(w.customers)-1)].id,
		Amount: int64(w.random.between(1, 100)),
	}
	if t.To == c.id || w.random.percent(30) {
		t.From, t.To = bank, c.id // a deposit
	}
	if c.previous.ID != "" && w.random.percent(5) {
		// A mistake: an ID that was already used, with another amount. The
		// ledger must refuse it and keep the first payment as it was.
		t = c.previous
		t.Amount++
		c.command = ledger.Command{Transfer: &t}
		return
	}
	c.command = ledger.Command{Transfer: &t}
	c.previous = t
	w.checker.asked[t.ID] = t
}

// receive handles an answer. Answers to older requests are ignored.
func (c *customer) receive(w *world, number int, answer ledger.Code) error {
	if !c.waiting || number != c.number {
		return nil
	}
	c.waiting = false
	if c.command.OpenAccount != nil {
		if answer != ledger.OK {
			return fmt.Errorf("opening account %s was refused: %s", c.command.OpenAccount.ID, answer)
		}
		c.opened++
		w.checker.accounts = append(w.checker.accounts, c.command.OpenAccount.ID)
		return nil
	}
	t := *c.command.Transfer
	if w.checker.asked[t.ID] != t { // the deliberate mistake
		if answer != ledger.IDReused {
			return fmt.Errorf("payment %s was sent again with another amount and the answer was %q", t.ID, answer)
		}
		return nil
	}
	return w.checker.answered(t, answer)
}
