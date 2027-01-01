# unbreakable-ledger

A payment database in Go that keeps every confirmed payment, exactly once, through crashes and disk failures. It comes with a simulator that tries to prove it wrong.

This is part 1: one server. Part 2 will add three servers that copy each other, and a public page where anyone can try to break it.

## Break it yourself

You need Go 1.24 or newer. There is nothing else to install.

```bash
go run ./cmd/sim run -seed 3
```

Seed 3 is one made-up disaster: customers on a bad network, several crashes, and a disk that quietly damages a file. The run ends like this:

```
  491  the disk is damaged: sector 1 of log-00000000000000000034 had one bit flipped
  516  the server refuses to start: confirmed data is damaged: block 40 cannot be read, and blocks up to 62 were confirmed
```

Now run the same disaster with one safety rule turned off:

```bash
go run ./cmd/sim run -seed 3 -off check-marker
```

```
  491  the disk is damaged: sector 1 of log-00000000000000000034 had one bit flipped
  516  the server is up with 39 blocks
  ...
  516  PROBLEM: payment customer-4-pay-12 was confirmed to the customer (ok) and is now gone
```

Without the rule, the server takes the damage for a half-finished write, throws away 23 blocks of confirmed payments and carries on as if nothing happened.

## Results

`go run ./cmd/sim many -runs 10000` took 34 seconds on a 4-core Linux cloud machine:

| | |
|---|---:|
| Runs with a broken promise | **0 of 10,000** |
| Answers to customers, checked against the ledger | 986,090 |
| Power cuts | 80,294 |
| Program crashes | 68,212 |
| Failed saves | 29,091 |
| Damaged disk sectors | 7,005 |
| Refused to start, always with a damaged disk | 1,806 |

A test that always passes proves little, so there is a second check. Each safety rule is turned off in turn, and the simulator has to notice (`go run ./cmd/sim rules -runs 1000`):

| Rule turned off | What goes wrong | Caught in |
|---|---|---:|
| `save-first` | A power cut erases payments that customers were told about | 724 of 1,000 runs |
| `remember-ids` | A customer whose app retries is charged twice | 961 |
| `remember-refusals` | A late copy of a refused payment goes through | 721 |
| `stop-on-failed-save` | Payments are confirmed on top of a hole in the log | 51 |
| `save-again` | A payment that was only in memory is trusted, then lost | 101 |
| `check-marker` | Damage is mistaken for a half-finished write | 141 |
| `check-checksums` | Damaged data is read as if it were correct | 89 |
| `save-folder` | A power cut makes a whole file disappear | 707 |

Three more tests cover what random runs could miss:

- **Every step:** a fixed workload is cut off at each of its 101 disk operations, and then again at each of the first 24 operations of the recovery.
- **Every byte:** one bit is flipped in every byte of every file, one at a time. The server either shows exactly the right balances or refuses to start.
- **The real program:** it is killed 8 times with `kill -9` while 16 customers are paying, and every confirmed payment is still there.

### Speed

Measured on the same cloud machine (Xeon at 2.1 GHz, 4 cores), with the customers running on it too:

| Customers at once | Payments per second | Half within | 99% within |
|---:|---:|---:|---:|
| 1 | 2,017 | 0.46 ms | 1.12 ms |
| 16 | 18,306 | 0.80 ms | 2.19 ms |
| 64 | 30,470 | 1.68 ms | 5.64 ms |
| 256 | 46,332 | 4.69 ms | 16.45 ms |

Each answer waits for two forced saves, and payments that are waiting share them. Saves are quick on this machine's disk. Expect lower numbers on a laptop, where a forced save often takes several milliseconds.

## How it works

```
   real world                  simulator
   server (HTTP)               customers, bad network, checker
        \                       /
         node: save, then apply, then answer
           ledger: accounts and transfers
        /                       \
   real disk                   simulated disk
```

For each group of payments, the node:

1. writes them to the **log** as one numbered block with a checksum, and waits until the drive has saved it;
2. writes the block's number to the **marker** file, and waits again;
3. applies them to the balances in memory;
4. answers the customers.

After a crash it replays the log. If it can read every block up to the marker, nothing confirmed is missing, and it cuts off any half-finished rest. If it cannot, a confirmed payment is damaged, and it refuses to start.

[docs/EXPLAINED.md](docs/EXPLAINED.md) explains all of this from the beginning, with no Go knowledge needed for most of it.

## Run the server

```bash
go run ./cmd/ledger -data ./data
```

```bash
curl localhost:8080/accounts  -d '{"id":"bank","currency":"USD","may_go_negative":true}'
curl localhost:8080/accounts  -d '{"id":"ana","currency":"USD"}'
curl localhost:8080/transfers -d '{"id":"payment-1","from":"bank","to":"ana","amount":5000}'
curl localhost:8080/accounts/ana
```

Amounts are whole numbers of the smallest unit, so 5000 is 50 dollars. Sending `payment-1` again is safe: you get the first answer and no money moves. There is no login, so do not open the server to the internet as it is.

## Limits

- **One server cannot repair its only copy.** When a confirmed block is damaged, it stops and says so. Part 2 will fetch the block from another server.
- If the marker and the last block are both damaged before the server has had a chance to restart, the loss of that block can go unnoticed.
- It assumes that a drive writes each 512-byte sector completely or not at all, and that the folder listing is saved in order.
- All accounts and payments are kept in memory, and payments wait while a snapshot is written.
- It runs on Linux and macOS.

## Related work

Testing a database inside a simulated world is an established idea. [TigerBeetle](https://tigerbeetle.com/blog/2023-07-11-we-put-a-distributed-database-in-the-browser), a financial database, does it at a professional level, and [simledger](https://github.com/Eljo-M/simledger) does it for a replicated ledger in Go. Using a separate record to tell a crash from damage follows [Protocol-Aware Recovery for Consensus-Based Storage](https://www.usenix.org/conference/fast18/presentation/alagappan) (FAST 2018). The code here is written from scratch and uses only Go's standard library.

## Tests

```bash
go test ./...          # everything
go test -short ./...   # fewer simulated disasters
```
