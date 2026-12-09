#!/usr/bin/env bash
# Three-minute DeskTape walkthrough: close -> incident -> replay -> analyst.
set -euo pipefail
cd "$(dirname "$0")"
DESK=${DESK:-/tmp/desk-demo}
go build -o "$DESK" ./cmd/desk

echo "== 1. Closing report (hand-checkable ₹76 fixture)"
"$DESK" close -file testdata/fixtures/two_contract/dataset.json

echo; echo "== 2. Seeded incident: shared exposure and the fourth trader"
"$DESK" close -file testdata/fixtures/incident_three_traders/dataset.json

echo; echo "== 3. Book replay with a healed sequence gap (4 workers)"
"$DESK" book -file testdata/fixtures/book_incident/book.json -workers 4

echo; echo "== 4. Execution sensitivity, marked at the dataset close"
"$DESK" scenario -book testdata/fixtures/book_incident/book.json \
  -venue NSE -instrument NIFTY-FUT -session 2026-12-09 \
  -side BUY -qty 5 -at 2026-12-09T10:10:00Z \
  -delays 0,50,100 -dataset testdata/fixtures/incident_three_traders/dataset.json

echo; echo "== 5. Local analyst (Qwen via Ollama)"
if curl -sf http://127.0.0.1:11434/api/version >/dev/null; then
  "$DESK" ask -prompt "Using testdata/fixtures/incident_three_traders/dataset.json: who ranked first by net P&L after fees, and what was T-CHURN's contribution during the drawdown interval? Quote exact amounts."
else
  echo "Ollama is not running; start ~/.local/ollama/bin/ollama serve to see this step."
fi

echo; echo "== 6. Observed NSE data: NIFTY 50 book, as-of lookup and scenario"
"$DESK" book -file testdata/fixtures/observed_nse/book.json \
  -at 2026-12-09T06:00:00Z -venue NSE -instrument NIFTY50 -session 2026-12-09
"$DESK" close -file testdata/fixtures/observed_nse/session.json | head -20
"$DESK" scenario -book testdata/fixtures/observed_nse/book.json \
  -dataset testdata/fixtures/observed_nse/session.json \
  -venue NSE -instrument NIFTY50 -session 2026-12-09 \
  -side BUY -qty 150 -at 2026-12-09T06:00:00Z -delays 0,100
