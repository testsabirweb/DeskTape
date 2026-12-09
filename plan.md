# Build an AI trading desk analyst

Give a desk manager one place to review the close, investigate an unexpected loss, and test how sensitive the desk was to execution conditions. Use Go for ingestion and analytics, CUDA C++ for parallel scenarios, and an AI assistant that retrieves evidence from both.

## The demo to build toward

A manager opens the closing report. Three traders using different strategies lost money in the same 12 minutes. The manager selects the drawdown, inspects a timeline of positions and quotes, and discovers that all three positions shared one underlying. They ask, “What happens to the rankings if market orders arrive 100 ms later?” The system replays eligible orders, displays estimated outcomes alongside actual results, and links the largest changes to specific orders.

Use a seeded synthetic incident for the public demo. Give it a known answer and include a fourth trader whose loss occurred earlier for a different reason. An investigator should be able to rule that trader out.

## Scope and starting decisions

- Start with one venue, one currency, one linear futures contract, and one trading session. Track three traders initially. Expand to 20 synthetic traders, several contracts and multiple sessions for the benchmark.
- Support marketable orders, partial fills, fees and position reversals. Add passive orders only after defining a queue model. Add multi-leg strategies when the input supplies reliable group IDs.
- Use synthetic orders, fills and a seeded order book so anyone can reproduce the first demo. Before publishing real market depth, verify historical coverage and redistribution rights. Label synthetic and observed inputs on every report.
- Use a local Go service, a CLI, Parquet and DuckDB for the first build. Add a shared analytics service such as ClickHouse when measured concurrency or latency justifies it. Run GPU benchmarks on the RTX 3060 and record its actual memory capacity.

## Data contracts

| Record | Minimum fields | Purpose |
|---|---|---|
| Instrument | instrument ID, underlying, expiry, tick size, currency value per tick per contract, venue session calendar | Convert price movement to money and compare related positions |
| Order | firm, desk, trader, strategy, order ID, instrument, side, quantity, arrival time, order type | Attribute activity and anchor execution scenarios |
| Fill or correction | source event ID, order ID, execution ID, quantity, price in ticks, fee in minor currency units, timestamp, revision or cancel reference | Reconstruct the ledger and reverse corrected events |
| Book event | venue, instrument, session, sequence, exchange timestamp, snapshot or delta, level, side, price, size | Reconstruct market state and detect missing messages |
| Valuation inputs | opening positions and cost basis, opening capital by trader, timestamped marks | Calculate daily P&L, drawdowns and comparable returns |
| Run manifest | dataset version, seed, code revision, scenario parameters and hardware | Reproduce a report and compare benchmarks |

Persist source events before transforming them. Use UTC internally and the venue calendar for trading dates. Preserve exchange sequence when timestamps coincide. Record the timestamp source for each feed and surface clock uncertainty where it could overwhelm a latency scenario.

## Build in this order

### 1. Close the books correctly

- [x] Create a deterministic fixture and implement a single-threaded reference ledger. Pick FIFO for realized P&L. Track open lots, realized P&L, mark-to-market P&L and fees separately. Daily net P&L includes the change in unrealized P&L since the prior close.
- [x] Start with a hand-checkable case. Buy 2 contracts at 100 ticks, sell 1 at 105, and mark the other at 103. With ₹10 per tick per contract and ₹4 total fees, the expected net is ₹76. Reimporting the input must still produce ₹76.
- [x] Cover overnight holdings, position flips, duplicates, corrected fills, missing marks and unknown strategy tags. A missing mark makes the affected valuation incomplete.
- [x] Produce the closing report with trader rankings by net P&L and return on allocated capital, biggest closed-position win and loss, and strategy results. Show sample count, costs, drawdown and profit concentration. Define a closed position as a flat-to-flat episode per account, strategy and instrument. Split reversals at zero.

**Finish when** every desk total reconciles to its component positions and a reader can open the fills behind any number.

### 2. Reconstruct the market in parallel

- [ ] Partition book events by venue, instrument and session. Use bounded Go worker pools across independent partitions and apply events in sequence within each book. Restore opening snapshots and carry prior positions across session boundaries.
- [ ] Checkpoint source offsets, snapshot sequence and input version. Publish complete partitions atomically. Retry an interrupted job and compare output checksums against an uninterrupted run.
- [ ] Mark a book unreliable after a sequence gap until a valid snapshot restores it. For large files, stream batches with bounded queues and record peak memory.
- [x] Build an as-of lookup for the latest valid book at or before a requested timestamp. Test that a later quote can never leak into an earlier lookup.

**Finish when** one worker and multiple workers produce identical snapshots and restarting a job preserves totals.

### 3. Investigate incidents and shared exposure

- [ ] Build a marked desk-equity timeline. Let a manager select a peak-to-trough interval and rank the traders, strategies and instruments contributing to its change.
- [ ] Show the positions each trader already held at the start, fills during the interval, market movement, fees, and changes in signed exposure by underlying. For linear futures, compute signed notional using contract quantity, price and multiplier. Display gross and net figures so offsetting trades remain visible.
- [ ] Compare fill prices with a documented benchmark such as the valid midquote at order arrival. Keep slippage analysis separate from the reconciled P&L bridge to avoid double-counting. Mark intervals with incomplete book coverage.
- [ ] Extend the seeded fixture across correlated instruments. Test whether apparently independent strategies lose together in historical or specified price shocks. Display the shock assumptions and exposures in effect at the time.

**Finish when** the incident view identifies the seeded shared exposure, accounts for the loss interval, and excludes the unrelated trader. Record an observation as a hypothesis whenever the data cannot establish its cause.

### 4. Build the execution simulator on CPU, then CUDA

- [ ] Implement a CPU reference that holds order decisions fixed. For each order, test delays such as 0, 10, 50 and 100 ms and size multipliers such as 0.5×, 1× and 2×. Round to whole contracts using a documented rule. Select the valid book at simulated arrival and consume displayed opposing levels up to available size.
- [ ] Return filled and unfilled quantity, fill value, average price, benchmark difference and excluded-order reason. Aggregate using matched quantities or explicitly value residual positions at a common horizon. Show coverage before comparing strategy rankings.
- [ ] Treat isolated order replays as execution-cost sensitivity estimates. For a scenario P&L ranking, run the simulated fills through a separate ledger, preserve opening inventory and apply the same closing marks and fees. If several desk orders consume the same liquidity, label the independent-order assumption or run a shared-book scenario sequentially within each instrument.
- [ ] Implement the parallel CUDA kernel behind a small C ABI called from Go via cgo. Batch requests, pack book levels in contiguous arrays and reuse device buffers. Parallelize independent order/scenario combinations. Keep the CPU path available on machines without a GPU.
- [ ] Compare CPU and GPU outputs on thin books, partial fills, equal timestamps, gaps and out-of-range requests. Require identical quantities and integer fill values for supported input ranges. Check arithmetic overflow bounds before scaling.

**Finish when** the same scenario manifest yields matching CPU/GPU results and the UI identifies actual versus simulated P&L. Limit the initial simulator to one venue. Routing comparisons need synchronized feeds from each candidate venue.

### 5. Add an AI analyst with evidence

- [ ] Expose typed read-only tools such as get_desk_close, explain_drawdown, compare_exposures and run_execution_scenario. Each tool returns units, timestamps, dataset version, coverage, record IDs and limitations.
- [ ] Have the model select tools and explain their outputs. Generate official totals and rankings in the ledger. Validate every displayed numerical claim against a tool result and link it to the corresponding report or trade.
- [ ] Enforce firm and desk access in the query layer. Apply per-request scenario budgets and cache by data version, permissions and parameters.
- [ ] Evaluate questions with known answers, including “Who led after fees?”, “Which strategies shared the same underlying?”, “What changed at 100 ms?” and “Why is this interval inconclusive?” Test an unauthorized cross-desk query as well.

**Finish when** a manager can go from briefing to incident to replay in one session, and missing evidence produces an explicit uncertainty statement.

## Benchmark sheet

Generate scale tiers by increasing sessions, instruments and independent scenarios. A useful initial target is 1 million, 10 million and 100 million market events if storage permits. Report measured volumes. Keep orders, market events and simulated scenarios as separate counts.

| Experiment | Compare | Record |
|---|---|---|
| Ingestion and reconstruction | 1, 2, 4 and 8 Go workers on identical partitions | Events/second, wall time, peak RAM, output checksum, bytes read |
| Execution replay | Single-thread CPU, multicore Go and CUDA at increasing batch sizes | End-to-end latency including packing and transfers, kernel time, scenarios/second, peak VRAM, parity failures |
| Interactive investigation | Cold and warm queries over the same incident set | Median and p95 time to open a report, inspect evidence and compare scenarios |
| Recovery | Interrupted run and late correction versus clean rebuild | Time to consistent output, partitions touched, mismatched totals |

Record machine specs, software versions, command, seed, batch size and repeat count. Report median and spread across runs. Identify the smallest workload where the GPU wins end to end, even if the CPU wins at all sizes tested.

## Demonstrate client impact

Recruit a willing desk manager or analyst. Prepare two comparable historical or synthetic incidents with adjudicated answers. Have them investigate one with their normal workflow and one with the prototype. If multiple users participate, alternate task and tool order.

| Measure | Capture |
|---|---|
| Time to verified explanation | Minutes until the user identifies the impacted positions and supplies the supporting records |
| Accuracy | Correct contributors, missed contributors, unsupported claims and unresolved data gaps |
| Manual effort | Files opened, queries written and trades inspected |
| Decision impact | What the reviewer chose to investigate next and whether they later confirmed the finding |

Report sample size, baseline, outcome and limitations. A timed solo demo is an engineering demonstration. Reserve client-impact claims for an observed pilot and label projected savings separately.

## First coding session

1. Create a Go module with a desk CLI and folders for ledger, market replay, scenarios and test fixtures. Add the GPU implementation after the reference engine works.
2. Write the two-contract ₹76 fixture and the duplicate-import test.
3. Implement the first proposed CLI operation, desk close, which reads the fixture and prints the trader, realized P&L, unrealized P&L, fees and net.
4. Commit the input, expected report and one command to reproduce it. Build the three-trader incident on that foundation.

## Portfolio release checklist

- [ ] One-command synthetic demo with a fixed seed and a CPU fallback.
- [ ] Three-minute walkthrough from closing report to exposure overlap to replay.
- [ ] Architecture notes showing partition boundaries, ordering guarantees, failure recovery and GPU memory layout.
- [ ] Reproducible CPU/GPU benchmark and accuracy report.
- [ ] Pilot case study with permission, or a clearly labeled synthetic case study.

## Projects to study

- Team rankings, manager roles and same-day loss review. [Trading Metrics for Teams demo](https://www.youtube.com/watch?v=UencTBF1CAQ)
- Drill-down from portfolio execution quality to individual fills. [Trading Technologies post-trade analytics](https://tradingtechnologies.com/tca/tt-tca/post-trade-tca/)
- Participant-level order-book replay and AI-assisted investigation. [OneTick trade surveillance](https://www.onetick.com/trade-surveillance)
- Parallel simulation design and published GPU experiments. [JAX-LOB research paper](https://arxiv.org/abs/2308.13289)

