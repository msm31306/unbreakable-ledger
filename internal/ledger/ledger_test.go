package ledger

import (
	"bytes"
	"math"
	"testing"
)

func open(id, currency string, mayGoNegative bool) Command {
	return Command{OpenAccount: &Account{ID: id, Currency: currency, MayGoNegative: mayGoNegative}}
}

func pay(id, from, to string, amount int64) Command {
	return Command{Transfer: &Transfer{ID: id, From: from, To: to, Amount: amount}}
}

// newTestLedger has a bank, and Ana with 100.
func newTestLedger(t *testing.T) *Ledger {
	t.Helper()
	l := New(Rules{})
	for _, c := range []Command{
		open("bank", "USD", true), open("ana", "USD", false), open("ben", "USD", false),
		open("euro", "EUR", false), pay("start", "bank", "ana", 100),
	} {
		if got := l.Apply(c); got != OK {
			t.Fatalf("setup: got %s", got)
		}
	}
	return l
}

func wantBalance(t *testing.T, l *Ledger, id string, want int64) {
	t.Helper()
	if a, _ := l.Account(id); a.Balance != want {
		t.Errorf("%s has %d, want %d", id, a.Balance, want)
	}
}

func TestTransferAnswers(t *testing.T) {
	tests := []struct {
		name    string
		command Command
		want    Code
	}{
		{"enough money", pay("p", "ana", "ben", 100), OK},
		{"too little money", pay("p", "ana", "ben", 101), InsufficientFunds},
		{"unknown account", pay("p", "ana", "nobody", 1), AccountNotFound},
		{"other currency", pay("p", "ana", "euro", 1), CurrencyMismatch},
		{"zero", pay("p", "ana", "ben", 0), Invalid},
		{"negative, which would steal money", pay("p", "ana", "ben", -5), Invalid},
		{"to itself", pay("p", "ana", "ana", 5), Invalid},
		{"empty id", pay("", "ana", "ben", 5), Invalid},
		{"strange id", pay("a b", "ana", "ben", 5), Invalid},
		{"empty command", Command{}, Invalid},
		{"account with money in it", Command{OpenAccount: &Account{ID: "x", Currency: "USD", Balance: 5}}, Invalid},
		{"account opened again", open("ana", "USD", false), OK},
		{"account opened again in another currency", open("ana", "EUR", false), IDReused},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			l := newTestLedger(t)
			if got := l.Apply(test.command); got != test.want {
				t.Errorf("got %s, want %s", got, test.want)
			}
			if test.want != OK {
				wantBalance(t, l, "ana", 100)
				wantBalance(t, l, "ben", 0)
			}
		})
	}
}

func TestRetryMovesMoneyOnce(t *testing.T) {
	l := newTestLedger(t)
	for range 3 {
		if got := l.Apply(pay("p", "ana", "ben", 30)); got != OK {
			t.Fatalf("got %s", got)
		}
	}
	wantBalance(t, l, "ana", 70)
	wantBalance(t, l, "ben", 30)
	if got := l.Apply(pay("p", "ana", "ben", 31)); got != IDReused {
		t.Errorf("same id with another amount: got %s", got)
	}
	wantBalance(t, l, "ben", 30)
}

func TestRefusedStaysRefused(t *testing.T) {
	l := newTestLedger(t)
	l.Apply(pay("big", "ana", "ben", 500))
	l.Apply(pay("more", "bank", "ana", 1000))
	if got := l.Apply(pay("big", "ana", "ben", 500)); got != InsufficientFunds {
		t.Errorf("a late copy of a refused payment got %s", got)
	}
	wantBalance(t, l, "ben", 0)
}

func TestBalancesDoNotWrapAround(t *testing.T) {
	l := newTestLedger(t)
	l.Apply(open("bank2", "USD", true))
	if got := l.Apply(pay("a", "bank2", "ben", math.MaxInt64)); got != OK {
		t.Fatalf("got %s", got)
	}
	if got := l.Apply(pay("b", "ana", "ben", 1)); got != BalanceTooLarge {
		t.Errorf("receiver above the limit: got %s", got)
	}
	l.Apply(pay("c", "bank2", "ana", 1)) // bank2 is now at the lowest possible number
	if got := l.Apply(pay("d", "bank2", "ana", 1)); got != BalanceTooLarge {
		t.Errorf("sender below the limit: got %s", got)
	}
}

func TestSnapshotKeepsEverything(t *testing.T) {
	l := newTestLedger(t)
	l.Apply(pay("big", "ana", "ben", 500))
	l.Apply(pay("p", "ana", "ben", 30))
	first, err := l.Encode()
	if err != nil {
		t.Fatal(err)
	}
	copied, err := Decode(first, Rules{})
	if err != nil {
		t.Fatal(err)
	}
	second, _ := copied.Encode()
	if !bytes.Equal(first, second) {
		t.Errorf("not the same after a round trip:\n%s\n%s", first, second)
	}
	if got := copied.Apply(pay("p", "ana", "ben", 30)); got != OK {
		t.Errorf("retry after a snapshot: got %s", got)
	}
	wantBalance(t, copied, "ben", 30)
}
