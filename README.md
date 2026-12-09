# DeskTape

A reference trading desk analyst: ingest a session of orders, fills, marks
and opening inventory, close the books deterministically, and (later)
investigate drawdowns and replay execution scenarios.

Status: **step 1 (close the books) is implemented** — reference ledger,
closing report, CLI and fixtures. Market replay, incident investigation,
the CUDA execution simulator and the AI analyst are still to come.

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

JSON output for tooling:

```sh
./desk close -file testdata/fixtures/two_contract/dataset.json -json
```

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

## Tests

```sh
go test ./...
```

Covers the ₹76 hand check, FIFO ordering, shorts, reversals, overnight
holdings, missing marks, overflow, duplicates, corrections, unknown
strategy tags, JSON strictness, reconciliation and reproducible output.

## Not yet done

- Drawdown timeline for the closing report (needs the marked equity curve
  from step 3) and return-on-capital ranking for traders without allocated
  capital.
- Everything after step 1: parallel market replay, incident investigation,
  CPU/CUDA execution scenarios, AI analyst, benchmarks.
