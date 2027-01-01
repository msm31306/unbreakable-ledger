// Package ledger holds the money rules: accounts, transfers and balances.
//
// It is a pure state machine. It never reads the clock, a file or the network,
// so the same commands in the same order always give the same balances. Every
// other guarantee in this project (replay after a crash, exact simulation)
// depends on that.
package ledger

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
)

// Account is one place money can be.
type Account struct {
	ID       string `json:"id"`
	Currency string `json:"currency"`

	// MayGoNegative is true for accounts that stand for the outside world, such
	// as "bank". Money enters the ledger by leaving such an account, which keeps
	// the sum of all balances at exactly zero.
	MayGoNegative bool `json:"may_go_negative,omitempty"`

	// Balance is a whole number of the smallest unit, such as cents.
	Balance int64 `json:"balance"`
}

// Transfer moves money from one account to another. The customer chooses the
// ID, and sending the same ID again is how a retry is recognised.
type Transfer struct {
	ID     string `json:"id"`
	From   string `json:"from"`
	To     string `json:"to"`
	Amount int64  `json:"amount"`
}

// Command is one change to the ledger. Exactly one field is set.
type Command struct {
	OpenAccount *Account  `json:"open_account,omitempty"`
	Transfer    *Transfer `json:"transfer,omitempty"`
}

// Code says what happened to a command.
type Code string

const (
	OK Code = "ok"

	// The command was not accepted and never will be, whatever the balances are.
	Invalid Code = "invalid"
	// The ID was already used for something different.
	IDReused Code = "id_reused"

	// The transfer was refused because of the state of the accounts.
	AccountNotFound   Code = "account_not_found"
	CurrencyMismatch  Code = "currency_mismatch"
	InsufficientFunds Code = "insufficient_funds"
	BalanceTooLarge   Code = "balance_too_large"
)

// Record is a transfer together with the answer it got.
type Record struct {
	Transfer Transfer `json:"transfer"`
	Result   Code     `json:"result"`
}

// Rules are the safety rules of this package. They are always on in the real
// server. The simulator turns one off at a time to show why it exists.
type Rules struct {
	ForgetTransferIDs bool // do not recognise retries
	ForgetRejections  bool // recognise retries only of transfers that succeeded
}

// Ledger is the current state of all accounts.
type Ledger struct {
	rules    Rules
	accounts map[string]*Account
	records  map[string]Record // by transfer ID
	history  []string          // transfer IDs in the order they were applied
}

func New(off Rules) *Ledger {
	return &Ledger{
		rules:    off,
		accounts: map[string]*Account{},
		records:  map[string]Record{},
	}
}

// Validate checks the parts of a command that do not depend on any balance.
// Invalid commands are refused before they are saved.
func Validate(c Command) error {
	switch {
	case c.OpenAccount != nil && c.Transfer != nil:
		return fmt.Errorf("a command must do one thing")
	case c.OpenAccount != nil:
		a := c.OpenAccount
		if !validID(a.ID) {
			return fmt.Errorf("account id must be 1 to 64 letters, digits or - _ . :")
		}
		if !validCurrency(a.Currency) {
			return fmt.Errorf("currency must be three capital letters, such as USD")
		}
		if a.Balance != 0 {
			return fmt.Errorf("a new account starts at zero; use a transfer to add money")
		}
		return nil
	case c.Transfer != nil:
		t := c.Transfer
		if !validID(t.ID) || !validID(t.From) || !validID(t.To) {
			return fmt.Errorf("ids must be 1 to 64 letters, digits or - _ . :")
		}
		if t.From == t.To {
			return fmt.Errorf("a transfer needs two different accounts")
		}
		if t.Amount <= 0 {
			return fmt.Errorf("amount must be above zero")
		}
		return nil
	default:
		return fmt.Errorf("empty command")
	}
}

// Apply runs one command and returns the answer for the customer.
func (l *Ledger) Apply(c Command) Code {
	if Validate(c) != nil {
		return Invalid
	}
	if c.OpenAccount != nil {
		return l.openAccount(*c.OpenAccount)
	}
	return l.transfer(*c.Transfer)
}

func (l *Ledger) openAccount(a Account) Code {
	if old, exists := l.accounts[a.ID]; exists {
		if old.Currency != a.Currency || old.MayGoNegative != a.MayGoNegative {
			return IDReused
		}
		return OK // a retry: the account is already there
	}
	l.accounts[a.ID] = &a
	return OK
}

func (l *Ledger) transfer(t Transfer) Code {
	if old, seen := l.records[t.ID]; seen && !l.rules.ForgetTransferIDs {
		if old.Transfer != t {
			return IDReused
		}
		// A refused transfer stays refused, even if the money is there now. The
		// customer was told no, and a late copy of the request must not turn
		// that into a payment.
		if old.Result == OK || !l.rules.ForgetRejections {
			return old.Result
		}
	}
	result := l.move(t)
	l.records[t.ID] = Record{Transfer: t, Result: result}
	l.history = append(l.history, t.ID)
	return result
}

// move changes both balances, or neither.
func (l *Ledger) move(t Transfer) Code {
	from, to := l.accounts[t.From], l.accounts[t.To]
	if from == nil || to == nil {
		return AccountNotFound
	}
	if from.Currency != to.Currency {
		return CurrencyMismatch
	}
	if !from.MayGoNegative && from.Balance < t.Amount {
		return InsufficientFunds
	}
	// Go integers wrap around silently, so check before adding.
	if from.Balance < math.MinInt64+t.Amount || to.Balance > math.MaxInt64-t.Amount {
		return BalanceTooLarge
	}
	from.Balance -= t.Amount
	to.Balance += t.Amount
	return OK
}

// Account returns a copy of one account.
func (l *Ledger) Account(id string) (Account, bool) {
	a, ok := l.accounts[id]
	if !ok {
		return Account{}, false
	}
	return *a, true
}

// Record returns a transfer and the answer it got.
func (l *Ledger) Record(id string) (Record, bool) {
	r, ok := l.records[id]
	return r, ok
}

// State is everything in the ledger, in a fixed order.
type State struct {
	Accounts []Account `json:"accounts"`
	Records  []Record  `json:"records"`
}

// State copies the whole ledger. Go visits maps in a random order, so accounts
// are sorted and transfers keep the order they were applied in.
func (l *Ledger) State() State {
	s := State{Accounts: []Account{}, Records: []Record{}}
	for _, a := range l.accounts {
		s.Accounts = append(s.Accounts, *a)
	}
	sort.Slice(s.Accounts, func(i, j int) bool { return s.Accounts[i].ID < s.Accounts[j].ID })
	for _, id := range l.history {
		s.Records = append(s.Records, l.records[id])
	}
	return s
}

// Encode turns the state into bytes for a snapshot.
func (l *Ledger) Encode() ([]byte, error) { return json.Marshal(l.State()) }

// Decode rebuilds a ledger from a snapshot.
func Decode(data []byte, off Rules) (*Ledger, error) {
	var s State
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, err
	}
	l := New(off)
	for _, a := range s.Accounts {
		l.accounts[a.ID] = &a
	}
	for _, r := range s.Records {
		l.records[r.Transfer.ID] = r
		l.history = append(l.history, r.Transfer.ID)
	}
	return l, nil
}

func validID(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for _, c := range []byte(s) {
		letter := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
		digit := c >= '0' && c <= '9'
		if !letter && !digit && c != '-' && c != '_' && c != '.' && c != ':' {
			return false
		}
	}
	return true
}

func validCurrency(s string) bool {
	if len(s) != 3 {
		return false
	}
	for _, c := range []byte(s) {
		if c < 'A' || c > 'Z' {
			return false
		}
	}
	return true
}
