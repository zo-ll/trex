#!/usr/bin/env python3
"""tables.py OUTDIR: Markdown tables of the medians in OUTDIR/results.jsonl."""
import json, statistics, sys
from collections import defaultdict

rows = [json.loads(l) for l in open(sys.argv[1] + "/results.jsonl") if l.strip()]
by = defaultdict(list)
for r in rows:
    if "error" not in r["result"]:
        by[(r["scenario"], r["args"], r["build"])].append(r["result"])


def med(vals):
    vals = [v for v in vals if v is not None]
    return statistics.median(vals) if vals else None


def rng(vals):
    vals = [v for v in vals if v is not None]
    return (min(vals), max(vals)) if vals else (None, None)


def fmt(v, nd=1):
    if v is None:
        return "–"
    return f"{v:.{nd}f}"


def table(scenario, argsets, fields, title):
    print(f"\n#### {title}\n")
    head = "| Case | Build | Runs | " + " | ".join(f[1] for f in fields) + " |"
    print(head)
    print("|" + " --- |" * (3 + len(fields)))
    for args, label in argsets:
        for build in ("main", "branch"):
            rs = by.get((scenario, args, build), [])
            if not rs:
                continue
            cells = []
            for key, _, scale, nd in fields:
                vals = [key(r) for r in rs]
                vals = [v * scale if v is not None else None for v in vals]
                lo, hi = rng(vals)
                m = med(vals)
                cells.append(fmt(m, nd) + ("" if len(rs) < 2 or lo is None else f" ({fmt(lo, nd)}–{fmt(hi, nd)})"))
            print(f"| {label} | {build} | {len(rs)} | " + " | ".join(cells) + " |")


g = lambda k: (lambda r: r.get(k))
table("idle", [("0 30", "0 other sessions"), ("8 30", "8 other sessions"), ("32 30", "32 other sessions")],
      [(g("rss_kib"), "trex RSS MiB", 1 / 1024, 1), (g("cpu_s"), "trex CPU ms in 30 s", 1000, 0),
       (g("server_rss_kib"), "server RSS MiB", 1 / 1024, 1), (g("server_cpu_s"), "server CPU ms in 30 s", 1000, 0)],
      "Idle: trex shows one quiet session")
table("event_load", [("8 30 0.1", "8 sessions, 10 changes/s each"), ("32 30 0.1", "32 sessions, 10 changes/s each"),
                     ("32 30 0.02", "32 sessions, 50 changes/s each")],
      [(g("cpu_s"), "trex CPU ms", 1000, 0), (g("hwm_kib"), "trex peak RSS MiB", 1 / 1024, 1),
       (g("rss_after_kib"), "trex RSS after MiB", 1 / 1024, 1), (g("notifications"), "OSC 777 sent", 1, 0),
       (g("server_cpu_s"), "server CPU ms", 1000, 0), (g("server_rss_kib"), "server RSS MiB", 1 / 1024, 1)],
      "Event load in other sessions, for 30 s")
table("start", [("0", "0 other sessions"), ("32", "32 other sessions (128 panes)")],
      [(g("first_frame_ms"), "first status line ms", 1, 1), (g("cpu_5s"), "CPU ms in the first 5 s", 1000, 0),
       (g("rss_kib"), "RSS MiB after 5 s", 1 / 1024, 1)],
      "Start")
table("picker", [("0", "0 other sessions"), ("32", "32 other sessions (128 panes)")],
      [(g("first_ms"), "first open ms", 1, 1), (g("second_ms"), "second open ms", 1, 1)],
      "Session picker: key to picker")
table("churn", [("300 8", "300 sessions made and destroyed, 8 alive")],
      [(lambda r: r["rss_kib"]["start"], "RSS start MiB", 1 / 1024, 1),
       (lambda r: r["rss_kib"]["middle"], "RSS middle MiB", 1 / 1024, 1),
       (lambda r: r["rss_kib"]["end"], "RSS end MiB", 1 / 1024, 1),
       (g("cpu_s"), "CPU ms in total", 1000, 0)],
      "Churn: sessions that come and go")
lat = [r["result"]["latency_ms"] for r in rows if r["scenario"] == "notify_latency" and "error" not in r["result"]]
if lat:
    vals = [v for v in lat[0] if v is not None]
    print(f"\n#### Notification latency, other session to OSC 777 (branch only)\n")
    print(f"{len(vals)} of {len(lat[0])} arrived. Median {fmt(med(vals), 2)} ms, min {fmt(min(vals), 2)} ms, max {fmt(max(vals), 2)} ms.")
