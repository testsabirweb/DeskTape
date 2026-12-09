#!/usr/bin/env python3
"""Build DeskTape fixtures from observed Indian market data (NSE).

  book <outdir> <date YYYY-MM-DD> [chart.json]
      Yahoo Finance ^NSEI (NIFTY 50 index) 1-minute bars for one NSE
      session. Yahoo serves 1-minute bars only for roughly the last 30
      days, so the committed fixture is frozen; rerunning with the same
      date inside that window reproduces it byte for byte. Pass a saved
      Yahoo chart response as chart.json to skip the fetch (for example
      when Yahoo rate-limits). Writes:
        book.json     one SNAPSHOT per bar: five price levels a side
                      around the observed index level (best bid one tick
                      below, best ask one tick above, so a two-tick
                      spread), with modelled depth sizes. An index has no
                      order book: only the level is observed.
        session.json  a close dataset on the same session. The index level
                      is treated as a futures-like proxy with a modelled
                      50-unit lot. Marks are the first, highest, lowest and
                      last 1-minute closes and their times, so every mark
                      sits on the book's mid; the demo fills are synthetic,
                      priced and timed at those marks.

  marks <out.json> <date YYYYMMDD>
      NSE F&O bhavcopy for one trading day. The nearest-expiry NIFTY future
      becomes a close dataset with its observed open, high, low and close
      and the exchange lot size. Bhavcopy has no intraday timeline, so the
      times of the high and low marks and of the fills are illustrative.

Prices are integer ticks of 0.05 (NIFTY tick size): ticks = price / 0.05.
"""
import datetime
import io
import json
import os
import sys
import urllib.error
import urllib.request
import zipfile

UA = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120 Safari/537.36"
TICK = 0.05
SIZES = [75, 150, 300, 600, 1200]  # modelled contracts at 1..5 ticks from the level
INDEX_LOT = 50  # modelled lot for the index proxy
FEE_MINOR = 2000  # modelled ₹20 brokerage per fill
CAPITAL_MINOR = 1000000000  # ₹1 crore per trader
TRADERS = ("T-MOM", "T-REV", "T-SCLP")


def fetch(url):
    req = urllib.request.Request(url, headers={"User-Agent": UA, "Referer": "https://www.nseindia.com/"})
    try:
        with urllib.request.urlopen(req, timeout=60) as resp:
            return resp.read()
    except (urllib.error.URLError, TimeoutError) as e:
        raise SystemExit(f"fetch {url}: {e}")


def to_ticks(price):
    return int(round(float(price) / TICK))


def iso(ts):
    return datetime.datetime.fromtimestamp(ts, datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def demo_fills(prefix, inst, o, h, l, c):
    """Seven fills across three traders at the session's open, high, low and
    close. Each argument is (price_ticks, ts)."""
    fill = lambda eid, trader, strategy, side, qty, at: {
        "source_event_id": f"{prefix}-{eid}", "execution_id": eid, "order_id": f"O-{eid}",
        "trader": trader, "strategy": strategy, "instrument": inst, "side": side,
        "qty": qty, "price_ticks": at[0], "fee_minor": FEE_MINOR, "ts": at[1],
    }
    return sorted([
        fill("M1", "T-MOM", "breakout", "BUY", 2, o),
        fill("M2", "T-MOM", "breakout", "BUY", 1, h),
        fill("M3", "T-MOM", "breakout", "SELL", 3, c),
        fill("R1", "T-REV", "meanrev", "SELL", 1, h),
        fill("R2", "T-REV", "meanrev", "BUY", 1, l),
        fill("S1", "T-SCLP", "scalp", "BUY", 1, o),
        fill("S2", "T-SCLP", "scalp", "SELL", 1, c),
    ], key=lambda f: f["ts"])


def ohlc_marks(inst, *points):
    return sorted(({"instrument": inst, "mark_ticks": px, "ts": ts} for px, ts in points), key=lambda m: m["ts"])


def session_doc(version, source, day, inst, instrument, close_ts, marks, fills):
    return {
        "version": version, "label": "observed", "source": source,
        "firm": "DESK", "desk": "INDEX", "venue": "NSE", "exec_session": day,
        "currency": "INR", "session_close": close_ts,
        "instruments": [instrument],
        "capital": [{"trader": t, "capital_minor": CAPITAL_MINOR} for t in TRADERS],
        "marks": marks, "fills": fills,
    }


def book(outdir, date, saved=None):
    day = datetime.date.fromisoformat(date)
    start = int(datetime.datetime(day.year, day.month, day.day, tzinfo=datetime.timezone.utc).timestamp())
    if saved:
        with open(saved, "rb") as fh:
            raw = fh.read()
    else:
        raw = fetch(
            "https://query1.finance.yahoo.com/v8/finance/chart/%5ENSEI"
            f"?interval=1m&period1={start}&period2={start + 86400}"
        )
    chart = json.loads(raw).get("chart") or {}
    if chart.get("error") or not chart.get("result"):
        raise SystemExit(f"Yahoo returned no ^NSEI bars for {date}: {chart.get('error')}")
    res = chart["result"][0]
    quote = (res.get("indicators", {}).get("quote") or [{}])[0]
    bars = [
        {"time": iso(ts), "close": c}
        for ts, c in zip(res.get("timestamp") or [], quote.get("close", []))
        if c is not None and start <= ts < start + 86400
    ]
    if not bars:
        raise SystemExit(f"no complete ^NSEI bars for {date} (holiday, or outside Yahoo's 1-minute window?)")
    inst, session = "NIFTY50", date

    events = []
    for seq, b in enumerate(bars, start=1):
        mid = to_ticks(b["close"])
        for side, sign in (("BID", -1), ("ASK", 1)):
            for n, size in enumerate(SIZES, start=1):
                events.append({
                    "venue": "NSE", "instrument": inst, "session": session,
                    "seq": seq, "ts": b["time"], "kind": "SNAPSHOT", "side": side,
                    "price_ticks": mid + sign * n, "size": size,
                })

    os.makedirs(outdir, exist_ok=True)
    write(os.path.join(outdir, "book.json"), {
        "version": f"nse-nifty50-yahoo-1m-{session}",
        "label": "observed",
        "source": (
            "Yahoo Finance ^NSEI 1-minute bars (NSE, INR): index level observed at each bar close; "
            "an index has no order book, so the touch, ladder and depth sizes are modelled"
        ),
        "events": events,
    })
    print(f"wrote {len(events)} rows across {len(bars)} minutes to {outdir}/book.json")

    # Use 1-minute closes so each mark is the mid of the book at that minute.
    at = lambda b: (to_ticks(b["close"]), b["time"])
    o, c = at(bars[0]), at(bars[-1])
    h = at(max(bars, key=lambda b: b["close"]))
    l = at(min(bars, key=lambda b: b["close"]))
    write(os.path.join(outdir, "session.json"), session_doc(
        f"nse-nifty50-yahoo-1m-{session}-session",
        "Yahoo Finance ^NSEI 1-minute bars (NSE, INR): first, highest, lowest and last 1-minute closes "
        "and their times observed; "
        "index traded as a futures-like proxy with a modelled 50-unit lot; fills synthetic at those "
        "levels; ₹20 brokerage per fill modelled",
        session, inst,
        {"id": inst, "underlying": inst, "tick_size": "0.05",
         "tick_value_minor": int(round(INDEX_LOT * TICK * 100)), "currency": "INR"},
        c[1], ohlc_marks(inst, o, l, h, c), demo_fills("YAHOO", inst, o, h, l, c),
    ))
    print(f"wrote NIFTY50 session O {o[0]} H {h[0]} L {l[0]} C {c[0]} ticks to {outdir}/session.json")


def marks(out, date):
    url = f"https://nsearchives.nseindia.com/content/fo/BhavCopy_NSE_FO_0_0_0_{date}_F_0000.csv.zip"
    try:
        zf = zipfile.ZipFile(io.BytesIO(fetch(url)))
        name = zf.namelist()[0]
    except (zipfile.BadZipFile, IndexError):
        raise SystemExit(f"bhavcopy {date} is not a zip archive (holiday or not yet published?)")
    rows = [line.split(",") for line in io.TextIOWrapper(zf.open(name), "utf-8-sig").read().splitlines()]
    head = {k: i for i, k in enumerate(rows[0])}
    need = ("TckrSymb", "FinInstrmTp", "XpryDt", "BizDt", "FinInstrmNm",
            "OpnPric", "HghPric", "LwPric", "ClsPric", "NewBrdLotQty")
    missing = [k for k in need if k not in head]
    if missing:
        raise SystemExit(f"bhavcopy {date} lacks columns {missing}")
    fut = [r for r in rows[1:] if r[head["TckrSymb"]] == "NIFTY" and r[head["FinInstrmTp"]] == "IDF"]
    if not fut:
        raise SystemExit(f"no NIFTY index futures in bhavcopy {date}")
    row = min(fut, key=lambda r: r[head["XpryDt"]])
    get = lambda k: row[head[k]]

    expiry, day, lot = get("XpryDt"), datetime.date.fromisoformat(get("BizDt")).isoformat(), int(get("NewBrdLotQty"))
    inst = f"NIFTY-{datetime.date.fromisoformat(expiry).strftime('%y%b').upper()}-FUT"
    at = lambda hhmm: f"{day}T{hhmm}:00Z"  # IST = UTC+5:30, so 03:45Z is the 09:15 IST open
    o = (to_ticks(get("OpnPric")), at("03:45"))
    h = (to_ticks(get("HghPric")), at("06:15"))
    l = (to_ticks(get("LwPric")), at("07:40"))
    c = (to_ticks(get("ClsPric")), at("10:00"))
    write(out, session_doc(
        f"nse-nifty-fut-bhavcopy-{day}",
        f"NSE F&O bhavcopy {day} ({get('FinInstrmNm')}, lot {lot}): open/high/low/close prices observed; "
        "times of the high, low and fills illustrative (bhavcopy has no intraday timeline); fills synthetic "
        "at those prices; ₹20 brokerage per fill modelled",
        day, inst,
        {"id": inst, "underlying": "NIFTY", "expiry": expiry, "tick_size": "0.05",
         "tick_value_minor": int(round(lot * TICK * 100)), "currency": "INR"},
        c[1], ohlc_marks(inst, o, h, l, c), demo_fills("BHAV", inst, o, h, l, c),
    ))
    print(f"wrote {inst} {day} lot {lot} (O {o[0]} H {h[0]} L {l[0]} C {c[0]} ticks) to {out}")


def write(path, doc):
    with open(path, "w") as fh:
        json.dump(doc, fh, indent=2)
        fh.write("\n")


def main():
    mode, args = (sys.argv[1] if len(sys.argv) > 1 else ""), sys.argv[2:]
    if mode == "book" and len(args) in (2, 3):
        book(*args)
    elif mode == "marks" and len(args) == 2:
        marks(*args)
    else:
        raise SystemExit(__doc__)


if __name__ == "__main__":
    main()
