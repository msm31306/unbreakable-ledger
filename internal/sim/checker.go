package sim

import (
	"fmt"

	"github.com/msm31306/unbreakable-ledger/internal/ledger"
)

// checker remembers what customers asked for and what they were told, and
// compares it with the ledger. It does its own arithmetic and shares no logic
// with package ledger, so a mistake there cannot hide itself.
type checker struct {
	asked    map[string]ledger.Transfer // every transfer a customer sent
	told     map[string]ledger.Code     // the answer the customer received
	toldIDs  []string                   // the same, in the order they were told
	accounts []string                   // accounts that customers know are open
}

func newChecker() *checker {
	return &checker{asked: map[string]ledger.Transfer{}, told: map[string]ledger.Code{}}
}

// answered records an answer that reached a customer.
func (c *checker) answered(t ledger.Transfer, answer ledger.Code) error {
	if before, again := c.told[t.ID]; again {
		if before != answer {
			return fmt.Errorf("the customer was told %q about payment %s, and later %q", before, t.ID, answer)
		}
		return nil
	}
	c.told[t.ID] = answer
	c.toldIDs = append(c.toldIDs, t.ID)
	return nil
}

// check returns an error if the ledger breaks any promise.
func (c *checker) check(state ledger.State) error {
	records := map[string]ledger.Record{}
	for _, r := range state.Records {
		records[r.Transfer.ID] = r
	}

	// 1. Everything customers were told is still true.
	for _, id := range c.toldIDs {
		r, found := records[id]
		if !found {
			return fmt.Errorf("payment %s was confirmed to the customer (%s) and is now gone", id, c.told[id])
		}
		if r.Result != c.told[id] {
			return fmt.Errorf("the customer was told %q about payment %s, and the ledger now says %q", c.told[id], id, r.Result)
		}
	}

	// 2. Every payment is one that a customer sent, and happened once.
	// 3. Each answer was the right one for the balances at that moment.
	balance := map[string]int64{}
	seen := map[string]bool{}
	for _, r := range state.Records {
		t := r.Transfer
		if seen[t.ID] {
			return fmt.Errorf("payment %s was processed twice", t.ID)
		}
		seen[t.ID] = true
		if c.asked[t.ID] != t {
			return fmt.Errorf("the ledger has payment %s as %d from %s to %s, which nobody sent", t.ID, t.Amount, t.From, t.To)
		}
		hasMoney := t.From == bank || balance[t.From] >= t.Amount
		switch r.Result {
		case ledger.OK:
			if !hasMoney {
				return fmt.Errorf("payment %s took %d from %s, which had only %d", t.ID, t.Amount, t.From, balance[t.From])
			}
			balance[t.From] -= t.Amount
			balance[t.To] += t.Amount
		case ledger.InsufficientFunds:
			if hasMoney {
				return fmt.Errorf("payment %s was refused although %s had %d", t.ID, t.From, balance[t.From])
			}
		}
	}

	// 4. The balances are the sum of the payments, and no money appeared or
	// disappeared.
	open := map[string]bool{}
	total := int64(0)
	for _, a := range state.Accounts {
		open[a.ID] = true
		total += a.Balance
		if a.Balance != balance[a.ID] {
			return fmt.Errorf("account %s shows %d, and its payments add up to %d", a.ID, a.Balance, balance[a.ID])
		}
	}
	if total != 0 {
		return fmt.Errorf("all balances together should be 0 and are %d", total)
	}
	for _, id := range c.accounts {
		if !open[id] {
			return fmt.Errorf("account %s was confirmed to the customer and is now gone", id)
		}
	}
	return nil
}
