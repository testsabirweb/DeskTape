# DeskTape

A reference trading desk analyst: ingest a session of orders, fills, marks
and opening inventory, close the books deterministically, and (later)
investigate drawdowns and replay execution scenarios.

Status: **steps 1–4 and the local analyst in step 5 are implemented** —
deterministic close, incident investigation with specified shocks, parallel
book replay with checkpoints and streaming, CPU and CUDA execution
scenarios with parity and benchmarks, and a local Qwen analyst with typed
evidence tools and firm/desk access control. The remaining plan item is a
real client pilot; per-request scenario budgets, response caching and
automated claim validation are optional follow-ups.

## Three-minute walkthrough

```sh
./demo.sh
```

Runs the ₹76 close, the seeded incident with drawdown attribution, a
four-worker book replay with a healed gap, a delay/size scenario marked at
the close, (when Ollama is up) the local analyst answering from the tools,
and an observed NIFTY 50 session built from live NSE data.

## Quick start

```sh
go build -o desk ./cmd/desk
./desk close -file testdata/fixtures/two_contract/dataset.json
```

The committed fixture buys 2 contracts at 100 ticks, sells 1 at 105, marks
the remaining contract at 103, and charges ₹4 total fees. The report must
show realised ₹50.00, unrealised ₹30.00, fees ₹4.00 and **net ₹76.00**.
`expected/close.txt` is the golden report; re-running the command is
byte-for-byte reproducible.

The seeded incident fixture puts three traders on different strategies long
the same underlying during a 12-minute fall, with a fourth trader who lost
earlier and was flat through the interval:

```sh
./desk close -file testdata/fixtures/incident_three_traders/dataset.json
```

It reports the drawdown interval (10:00 → 10:12), the ₹302 drawdown, and
contributors by trader, strategy and instrument; T-CHURN shows ₹0 of change
and can be ruled out. The interval view also shows the market move
(102→97 ticks), the signed and gross exposure by underlying at the peak,
and the fills and fees inside the interval. This is a synthetic case: the
report is labelled `synthetic` and seeded.

A correlated-instrument shock fixture applies a specified move to closing
positions across two underlyings:

```sh
./desk close -file testdata/fixtures/correlated_shock/dataset.json
```

Two independent strategies (carry on NIFTY, revert on BANKNIFTY) lose
−₹100 and −₹150 under a −5 tick broad selloff, while a hedged trader at
zero net exposure shows ₹0. The report prints the shock assumptions (move
per instrument, mark it is relative to) and the change by trader and
underlying. It is hypothetical and labelled synthetic.

Execution quality compares each fill with the valid midquote at the fill
timestamp and keeps slippage separate from the P&L bridge:

```sh
./desk tca -dataset testdata/fixtures/tca/dataset.json \
  -book testdata/fixtures/tca/book.json
```

The fixture buys at 101 and sells at 100 against a 100/101 book: both pay
half a tick (+5 half-ticks total for 3+2 contracts). The fill timestamp is
used as an arrival proxy because the dataset carries executions, not
orders; fills without a reliable two-sided book are excluded, not guessed.

JSON output for tooling:

```sh
./desk close -file testdata/fixtures/two_contract/dataset.json -json
```

## Observed Indian market data

`scripts/import_nse_observed.py` rebuilds two observed fixtures from live
NSE sources:

```sh
python3 -I scripts/import_nse_observed.py book testdata/fixtures/observed_nse 2026-12-09
python3 -I scripts/import_nse_observed.py marks \
  testdata/fixtures/observed_nse/dataset.json 20240102
```

`book` fetches Yahoo Finance `^NSEI` (NIFTY 50) 1-minute bars for one NSE
session and writes `book.json` (a five-level ladder per minute around the
observed index level) plus `session.json` (marks at the first, highest,
lowest and last 1-minute closes, with demo fills priced and timed at those
marks, so they sit on the book's mid). Yahoo serves 1-minute bars for
about 30 days, so the committed fixture is frozen; pass a saved chart
response as a fourth argument to rebuild without fetching. `marks` fetches
the NSE F&O bhavcopy and writes `dataset.json` with the nearest NIFTY
future's observed open, high, low, close and lot size.

```sh
./desk book -file testdata/fixtures/observed_nse/book.json \
  -at 2026-12-09T06:00:00Z -venue NSE -instrument NIFTY50 -session 2026-12-09
./desk close -file testdata/fixtures/observed_nse/session.json
./desk close -file testdata/fixtures/observed_nse/dataset.json
./desk scenario -book testdata/fixtures/observed_nse/book.json \
  -dataset testdata/fixtures/observed_nse/session.json \
  -venue NSE -instrument NIFTY50 -session 2026-12-09 \
  -side BUY -qty 150 -at 2026-12-09T06:00:00Z
```

Honesty note: NSE does not publish free order-book depth, tick trades or
fills, and an index has no order book at all. Observed: index levels and
their times (Yahoo), and futures open/high/low/close and lot size
(bhavcopy). Modelled: the two-tick touch, the ladder and its depth sizes,
the 50-unit lot on the index proxy, brokerage, all demo fills, and the
intraday times in the bhavcopy dataset. An `observed` dataset or book must
name its `source`, and close, book, scenario, TCA and every analyst tool
print it, so modelled pieces are not mistaken for exchange data.

## Design decisions so far

- **Integers only.** Prices are ticks; money is currency minor units (paise
  for INR), so totals are exact. Tick value per contract, not a float
  multiplier, converts ticks to money.
- **FIFO realised P&L**, with open lots kept separately from realised P&L,
  fees and unrealised value.
- **Daily net P&L** = realised + change in unrealised since the prior close
  − fees. Inventory carried overnight has its prior-close mark subtracted,
  so yesterday's gain is not double counted.
- **Reversals split at zero**: one flat-to-flat episode closes, a new one
  opens on the other side. A closed position is an episode per account,
  strategy and instrument.
- **Incomplete over wrong.** A position open at the close with no mark, or
  inventory with no prior-close mark, is reported as *incomplete*: realised
  P&L and fees are shown, net is withheld, and the desk total is flagged.
- **Idempotent import.** Identical duplicate executions are ignored and
  counted; the same execution ID with different content is an error. A fill
  may name an earlier execution in `corrects`, which removes it. Fills must
  be in non-decreasing UTC timestamp order.
- **Unknown strategy tags** become `UNKNOWN` and are surfaced in the report
  rather than dropped.
- **Every report carries its dataset version, seed and `synthetic` /
  `observed` label.**
- **No look-ahead in the equity curve.** Drawdown is computed from a
  timestamped mark series; the untimestamped closing mark is applied only
  at an explicit `session_close` time, never earlier. Points without a mark for an open position are marked
  incomplete, and a drawdown across them is labelled incomplete.
- **Drawdown attribution** compares each trader, strategy and instrument's
  net P&L at the peak sample with the trough sample. A trader flat through
  the interval appears with zero change rather than being silently dropped.

## Order-book replay

Book events are partitioned by venue, instrument and session. Independent
partitions replay in a bounded Go worker pool; within a partition, messages
apply in sequence order. A sequence gap marks the book unusable until a
snapshot restores it, and the as-of lookup never returns a book that is
unreliable or a quote timestamped after the requested time:

```sh
./desk book -file testdata/fixtures/book_incident/book.json -workers 4
./desk book -file testdata/fixtures/book_incident/book.json -checkpoint /tmp/desk-cp
./desk book -file testdata/fixtures/book_incident/book.json -checkpoint /tmp/desk-cp
./desk book -file testdata/fixtures/book_incident/book.json \
  -at 2026-12-09T10:15:20Z -venue NSE -instrument NIFTY-FUT -session 2026-12-09
```

The fixture seeds a gap between sequences 5 and 7 that the 10:15 snapshot
heals. Running with one worker and with four produces identical checksums,
which the tests assert. `-checkpoint` writes a manifest atomically on the
first run and verifies version, offset, sequence and checksums on a retry.
`-stream` decodes rows incrementally and feeds bounded per-partition queues
instead of materialising the file; it reports the peak heap and produces
the same checksums as the in-memory path.

## Replay benchmark

`go test ./internal/market -bench BenchmarkReplay -benchtime=300ms` replays
8 partitions × 5,000 messages (40,009 events) on an i5-13400F (Go 1.27.1,
linux/amd64):

| workers | events/s | ns/op |
|---|---|---|
| 1 | 398,671 | 100,353,777 |
| 2 | 639,663 | 62,545,647 |
| 4 | 988,103 | 40,489,799 |
| 8 | 978,067 | 40,905,292 |

Scaling flattens at four workers on this machine. The in-memory replay
keeps a top-of-book checkpoint per message (~90 MB for this run); the
`-stream` path bounds memory by queue depth instead of input size.

## Execution sensitivity (CPU core)

`internal/scenario` is the CPU reference for step 4: it holds order
decisions fixed, replays each at arrival + delay (0/10/50/100 ms and
others), scales quantity by a rational multiplier with documented
half-away-from-zero rounding and a one-contract floor, and consumes
displayed opposing levels at the simulated arrival. Results report filled
quantity, integer fill value, average price and an excluded reason when no
reliable book exists. Tests cover multi-level sweeps, bids vs asks, a book
that moves away, rounding, partial fills and gap exclusion. `desk scenario` replays one order with the same options:

```sh
./desk scenario -book testdata/fixtures/book_incident/book.json \
  -venue NSE -instrument NIFTY-FUT -session 2026-12-09 \
  -side BUY -qty 5 -at 2026-12-09T10:10:00Z -delays 0,10,50,100
```

Pass `-dataset` to mark the simulated fills at the dataset's closing mark and
run them through a separate ledger; the table gains a NET column and excluded
scenarios stay blank.

### CUDA execution engine

`internal/gpusim` packs independent scenarios (one thread each, levels in
contiguous arrays) behind a small C ABI called from Go via cgo, with a
pure-Go reference (`RunCPU`) and a no-CUDA stub. Build and test on the box:

```sh
bash internal/gpusim/build.sh            # nvcc -arch=sm_86 -> libgpusim.a
CGO_ENABLED=1 go test -tags cuda ./internal/gpusim ./internal/scenario
./desk scenario ... -gpu                 # falls back to CPU if unbuilt
```

Verified on an RTX 3060 (12 GB, driver 580, CUDA 11.5): 1,000 packed
scenarios match the CPU reference exactly, including partial fills, both
sides, empty books and the arrival midquote benchmark. Parity is also
pinned for thin one-level books, one-sided books, sequence-gap exclusion,
arrivals before the first snapshot, and equal timestamps.

Batch benchmark (3 levels per side, one CPU core vs GPU including packing
and transfers, `go test -tags cuda -bench BenchmarkScenarioBatch`):

| scenarios | CPU ns/op | GPU ns/op | GPU scenarios/s |
|---|---|---|---|
| 1,000 | 16,418 | 380,639 | 2.6M |
| 10,000 | 254,431 | 4,770,667 | 2.1M |
| 100,000 | 1,088,909 | 21,487,798 | 4.7M |

Device buffers are now pooled across calls (one growing block carved into
per-array pointers), which cut the 1k-scenario call from 538 to 381 µs.
The GPU still does not win end to end: host↔device transfers dominate a
3-level book, so no tested size is GPU-faster. The CPU path stays
authoritative until books are deep enough or scenarios heavy enough for
the transfer cost to amortize.

## Dataset format

One JSON document: `version`, `seed`, `label`, `currency`, `instruments`,
optional `opening`, `marks`, `capital`, and `fills`. Unknown fields are
rejected so typos cannot silently drop columns. See
`internal/dataset/dataset.go` for field-level detail.

## Layout

```
cmd/desk            CLI entry point
internal/app        command wiring and CLI tests
internal/dataset    JSON load, validation, dedupe, corrections
internal/ledger     FIFO reference ledger, episodes, valuation
internal/report     closing report (JSON + text), money formatting
testdata/fixtures   hand-checkable inputs and golden reports
```

## Local analyst evaluation

`desk ask` runs Qwen 2.5 7B Instruct locally through Ollama with the four
evidence tools. Verified answers on the committed fixtures:

- "Who led after fees, and what did T-CHURN contribute?" → T-CHURN,
  **-₹12.00**, contribution **₹0.00**, `incident-three-traders-v1`,
  `synthetic` — correct, including exact units.
- "Which strategies shared the same underlying?" → names breakout and
  momentum on NIFTY-FUT and rules out T-CHURN (₹0.00 contribution), with
  the 10:00→10:12 interval and ₹302.00 drawdown. The tool also returns an
  interval participant list (held at peak or traded inside it), so a
  strategy like meanrev that entered after the peak is no longer missed.
- "What changes at 100 ms?" → calls `run_execution_scenario`, reports 5
  contracts filled at 101.2 ticks for both 0 and 100 ms on the seeded book,
  with coverage 10000 bps — no change at this resolution.
- "Why is this interval inconclusive?" → on the `incomplete_marks` fixture
  it states the open position has no close mark, flags the missing
  allocated capital, and says a drawdown cannot be computed. Missing
  evidence produces an explicit uncertainty statement.
- Tool errors (missing file) become an explicit "evidence is missing"
  answer rather than an invented number.
- Every `₹` amount in an answer is checked against the tool transcripts.
  `desk ask -strict` fails if any amount does not appear in a tool result;
  asking for "net plus fees" produced ₹76.40 / ₹0.40, neither in evidence,
  and strict mode refused it.
- `-max-scenarios` caps the scenario budget per question; repeated tool
  calls with identical arguments and scope are served from a per-request
  cache and do not consume budget.

Firm/desk access control is enforced in the tool layer: datasets carry
`firm` and `desk`, `desk ask -firm/-desk` sets the allowed scope, and the
unauthorized test (`-firm OTHER`) is refused with an access-denied tool
error that the model reports instead of answering.

### Interactive latency

Process-level, warm, i5-13400F + RTX 3060 (`desk` binary, 20 runs unless
noted):

| operation | median | p95 |
|---|---|---|
| `close` on the seeded incident | 1.6 ms | 3.3 ms |
| `book` as-of lookup | 3.8 ms | 6.2 ms |
| `ask` (Qwen 7B on GPU, 3 runs) | 1.1 s | — |
| clean book replay (4 workers) | 2.0 ms | 4.8 ms |
| checkpoint verify (retry) | 6.3 ms | 6.9 ms |

## Architecture notes

- **Partition boundaries.** Ledger positions are keyed by trader, strategy
  and instrument; market books by venue, instrument and session. Books in
  different partitions share no state, which is what makes the worker pool
  and the GPU batching safe.
- **Ordering guarantees.** Fills and marks are UTC and non-decreasing in
  time; book messages apply in exchange sequence order, and rows that share
  a sequence must also share kind and timestamp. The as-of lookup binary
  searches the checkpoint history and returns nothing inside a gap.
- **Failure recovery.** A sequence gap marks the book unusable until a
  snapshot restores it. Checkpoints record input version, source offset,
  last sequence and checksums, and are published by temp-file rename; a
  retry must reproduce every checksum.
- **GPU memory layout.** Scenarios are packed one per thread: level prices
  and sizes live in contiguous arrays per side, with per-scenario offsets
  and counts. A single cached device block is grown on demand and reused
  across calls.
- **Units.** Prices are integer ticks; money is currency minor units;
  returns are integer basis points. Nothing in the official path is
  floating point except display-only average prices.

## Tests

```sh
go test ./...
```

Covers the ₹76 hand check, FIFO ordering, shorts, reversals, overnight
holdings, missing marks, overflow, duplicates, corrections, unknown
strategy tags, JSON strictness, reconciliation, reproducible output, the
seeded incident's drawdown interval and contributors, worker-count-
independent book replay, gap recovery, and as-of lookups that cannot see
later quotes.

## Not yet done

- Step 2 remainder: carrying positions across session boundaries.
- Steps 3–5: full incident investigation against book data, CPU/CUDA
  execution scenarios, AI analyst with evidence tools, benchmarks.

## License

MIT — see [LICENSE](LICENSE).
