# The ledger, explained from the beginning

## 1. What a ledger is

A ledger is a list of money movements. Every movement has two sides: it leaves one account and enters another. This is called double-entry bookkeeping, and it gives a free check. If you add up all balances, the answer must be zero.

Money from outside has to come from somewhere too, so there is an account called `bank` that is allowed to go below zero. When Ana deposits 50, the bank goes to -50 and Ana to +50.

Amounts are whole numbers of cents. Computers cannot store 0.1 exactly as a decimal fraction, and tiny errors add up when there are millions of payments.

**Code:** `internal/ledger/ledger.go`, function `move`.

## 2. The customer who presses twice

Ana pays, the payment goes through, and the answer gets lost on the way back. Her app does not know what happened, so it sends the payment again. Without protection she pays twice.

So her app gives each payment an ID, and the ledger remembers every ID with its answer. When the same ID comes again, the ledger repeats the old answer and moves nothing. The technical word is **idempotent**: doing it again changes nothing.

There is a less obvious case. Ana tries to pay 500 with 100 in her account, and is told no. Later she deposits 1,000. Then a delayed copy of the first request arrives. If the ledger tried it again, it would now go through, although Ana was told no. So refusals are remembered too.

**Code:** function `transfer` in the same file.

## 3. Why saving a file is hard

When a program writes to a file, the system keeps the data in memory for a while and says "done" at once. If the power fails, it is gone. To be sure, a program must ask for a forced save, called `fsync`, and wait.

Four things can still go wrong, and the simulated disk does all of them:

| Problem | What happens |
|---|---|
| Torn write | The power fails halfway, and only some pieces of the data are on the drive |
| Failed save | `fsync` reports an error. Calling it again can report success, although the data was dropped |
| Lost file | A new file's contents are saved, but the folder listing is not, so the file disappears |
| Damage | The drive returns wrong data later, without an error |

**Code:** `internal/sim/disk.go` keeps two versions of each file: what programs see, and what is really on the drive.

## 4. The life of a payment

1. All payments that are waiting become one **block**, with a number and a checksum. A checksum is a small number calculated from the data. If the data changes, it no longer matches.
2. The block goes to the end of the **log** file, followed by a forced save.
3. The block's number goes to the **marker** file, followed by another forced save.
4. The payments change the balances in memory.
5. The customers get their answers.

The order matters. Answer before step 2, and you can promise something that a power cut then erases. Answer before step 3, and a damaged last block would look like one that nobody was told about. Change the balances before saving, and another customer can see money that later never existed.

Saving several payments together is called **group commit**. A forced save takes about the same time for one payment as for a hundred, so the busier the server, the cheaper each payment gets.

**Code:** `Submit` and `save` in `internal/node/node.go`.

## 5. Starting again after a crash

The server loads the last **snapshot**, a full copy of all balances that it saves from time to time. Then it replays the log blocks that came after it.

At some point it may find a block that does not match its checksum. There are two explanations, and they need opposite reactions:

- **The power failed while writing it.** Nobody was told about these payments. Cut the block off and continue.
- **The disk damaged it later.** Customers were told these payments succeeded. Cutting it off, along with everything after it, would silently lose their money.

The bad block looks the same in both cases. The marker decides: it holds the number of the last block that may have been confirmed. A bad block after the marker was never confirmed. A bad block up to the marker was, so the server stops and asks for help.

Stopping sounds bad, but wrong balances are worse. A server that is down gets noticed in a minute. Missing money may take months.

**Code:** `internal/node/recover.go`. This is the most important file to understand.

### Two smaller details

**The marker has two copies.** Each write goes over the older one, so there is always one good copy, even if the other is damaged.

**Blocks after the marker are written again.** Suppose saving a block failed, and the program restarted while the computer kept running. The system may show the block from memory although it is not on the drive. Writing it again forces a real save.

## 6. The simulator

Waiting for real power cuts would take years. The simulator makes them up.

The ledger never uses the real clock, network or disk directly. In the simulator, time is a counter, the network is a list of messages, and the disk is a pair of byte arrays. Every random choice, such as which message gets lost or when the power fails, comes from a single number called the **seed**. The same seed makes the same choices, so a bug found once can be replayed as often as you like. This is called **deterministic simulation testing**.

The **checker** watches from outside. It remembers what each customer asked for and what they were told. It then does its own arithmetic and compares:

1. Everything customers were told is still true.
2. Every payment was sent by a customer, and happened once.
3. Every yes and no was right for the balance at that moment.
4. All balances add up to zero.

It also checks that the server never refuses to start when its disk is healthy. Otherwise a server that always refuses would pass every test.

**Code:** `world.go` runs the days, `customer.go` retries, `checker.go` checks, all in `internal/sim`.

## 7. A real bug it found

In the first full run, 396 of 2,000 seeds failed. Each time, the server claimed its data was damaged when nothing was wrong with the disk.

The cause was in the startup code. When a snapshot could not be read, the code took it as damaged and fell back to an older one. But in these runs the power had failed again, *while the server was starting up*, so the read had failed for another reason. The server drew the wrong conclusion, and would have told its owner that money was lost.

The fix was to treat "I could not read it" and "I read it and it is wrong" as two different things. A test written by hand would probably have missed this, because few people think of a crash during the recovery from a crash.

## 8. Go in two minutes

- `func (n *Node) Submit(...)` is a function that belongs to a `Node`, like a method in a Python class.
- Functions often return two values, a result and an error: `n, err := node.Open(...)`. There are no exceptions, so each error is handled where it happens.
- `disk.Disk` is an **interface**, a list of functions. Anything that has those functions can be used as a disk. This is how the same ledger runs on a real disk and on a simulated one.
- `go func() { ... }()` starts a **goroutine**, a very light thread. A **channel** passes values between goroutines. The server has many goroutines for HTTP, and exactly one that touches the ledger, so payments never need a lock.
- Go visits the entries of a map in a random order on purpose. The ledger sorts them before saving, or a replay would not be exact.

## 9. Questions an interviewer may ask

**What happens if the power fails right after the save and before the answer?**
The payment is saved, and the customer does not know. The app sends it again with the same ID and gets the original answer.

**Why two forced saves for each block? Is that not slow?**
One save cannot tell a half-finished last block from a damaged one. The second costs time, and grouping payments spreads that cost. At 256 customers the server handled about 46,000 payments per second on the test machine.

**Why not just use PostgreSQL?**
For a real company, you should. It solves many of the same problems. Building a small one shows that you know what the database does for you.

**Why one goroutine for all payments?**
Two payments from the same account must happen one after the other anyway. The slow part is the disk, not the processor. One goroutine also makes replays exact.

**What does `exactly once` mean here?**
The request can arrive many times, and the effect happens once. Nobody can make a network deliver a message exactly once.

**How do you know that the simulator would notice a bug?**
Each safety rule can be turned off, and a test checks that the simulator then finds harm. If nothing went wrong without a rule, either the rule would be useless or the simulator blind.

**What can it still not survive?**
Damage to confirmed data, because there is only one copy. It notices and stops, and part 2 adds more copies. Nor can a simulator find a problem that it does not simulate, such as a drive that breaks a rule the code relies on.

**Where did the ideas come from?**
Testing by simulation is known from FoundationDB and TigerBeetle. Telling a crash from damage with a separate record comes from a 2018 research paper, Protocol-Aware Recovery.
