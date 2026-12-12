# Copy-mode search: investigation (#102)

This note records the investigation of zo-ll/trex#102: the first search in
copy mode, and the first repeat after output, run on the UI loop of trex
and can stop it for a long time. It gives the measurements, the approaches
that were tried and why they were rejected, and the smallest upstream API
that trex needs to fix the stall. **trex has no production change from
this work.** The upstream work stays open in #102.

## Decision

trex keeps the search of libghostty, as it was at c7bf1b6. The
alternative, a scan in trex of the formatted text (PR #108), made the UI
fast. But four review rounds found cases where it returned a match that
did not exist, or missed one that did. Every fix added a new edge case.
A correct scan would have to copy, outside the library, the exact text
stream of the formatter and the state of the terminal at each step. The
current API cannot give that safely (see "Why the trex-side scan was
rejected"). Wrong navigation is worse than a slow search, so no part of the
scan ships.

## Measurements of the current search

`TestSearchProbe` in `internal/app/search_probe_test.go` measures the
phases on c7bf1b6 with libghostty-vt 1.0.2: 50,000 compressed lines in an
80×24 terminal with 64 MiB of history, `GOMAXPROCS=1`, two runs:

```sh
TREX_SEARCH_PROBE=1 GOMAXPROCS=1 go test -count=1 -v -run '^TestSearchProbe$' ./internal/app
```

| Case | Longest Feed | Ticks (total / longest) | Matches() | Points | Go bytes | After one more line |
|---|---|---|---|---|---|---|
| no match | 1.3–1.6 ms (45–54 ms total) | 1.4–1.5 ms / 84–97 µs | 0 | 0 | 0 | Feed 0.1–0.4 ms |
| common `e`, 250,000 entries | 9.1–9.3 ms | 40–41 ms / 0.5–0.7 ms | 16–18 ms | 26–27 ms | 14.0 MB | Feed 9.1–9.2 ms, Matches 15–17 ms, points 29–31 ms |
| dense `x`, 1,050,000 entries | 35.0–35.3 ms | 259–267 ms / 4.6–4.8 ms | 64–68 ms | 107–109 ms | 58.8 MB | Feed 37 ms, Matches 75–81 ms, points 109–111 ms |
| 4,097 x in one line of 64,000 x, 101,648 entries | 615–625 ms | 330–332 ms / 253–255 ms | 4.2–4.5 ms | 6.4–6.5 ms | 5.7 MB | Feed 309–310 ms |

The table counts **entries**, the selections that `Matches` returns, not
distinct matches. The probe counts them after the timed parts:

- In the first three cases, each entry has its own start, and they are in
  order from the newest (the bottom) to the oldest.
- For 4,097 x in a line of 64,000 x, the 101,648 entries have only 59,904
  distinct starts (64,000 − 4,097 + 1). At entry 41,744 the order breaks:
  (63,748) comes after (0,0). This is the same in both passes and in both
  runs. So a list of these entries, reversed, is not in order, and a binary
  search on it can go wrong.

With the search open, after the passes:

- 100 writes to the pane took 7–13 µs in all. A write does not bring the
  search up to date.
- `SelectNext` does bring it up to date first: 17–18 ms each (common),
  71–72 ms (dense), 310–312 ms (long text), and 0.06–0.2 ms with no match.
- `SelectedMatch` only reads the selection: with the conversion of its point,
  4–14 µs each.

End to end on c7bf1b6, `find` took 186–187 ms (common) and 449–539 ms
(dense) for the first search, and 55–58 ms and 196–220 ms after one line of
output. A 1 MiB pasted text took about 20 ms. The review measured 4.0 s for
a 4,097-byte text on a line of 250,000 x.

## Native API that was evaluated

- **`Run`.** It loops until the search is complete (`c/search.zig`), so one
  call has no bound.
- **`Feed` and `Tick`.** Each call does one portion of the work, but a
  portion has no time bound: up to 625 ms for a `Feed` and 255 ms for a
  `Tick` in the long-text case, and 35 ms for a `Feed` in the dense case. A
  `Feed` after output calls `Screen.pruneHistory`, which is O(entries in the
  history): 9 ms (common) and 37 ms (dense) after one appended line.
- **`Matches`.** It copies all entries, or returns `out_of_space` if the
  buffer is smaller (`c/search.zig`), so it cannot be paged. The entries are
  grid references (pins). A terminal change can make them invalid, so trex
  must convert each one to a point at once with `PointFromGridRef`. In the
  common and dense cases that conversion is the largest single cost
  (26–111 ms). The entries can repeat a start and break the order (see
  above).
- **`SelectNext` / `SelectPrevious`.** They bring the search up to date
  with the terminal first (a feed, `search/terminal.zig`), and then step
  from the selected match, not from the copy cursor: 17–312 ms each above.
- **`SelectedMatch`.** It only reads the selection (`c/search.zig`,
  `search/screen.zig`): microseconds. But it gives only the match that
  `SelectNext` or `SelectPrevious` chose.
- **`MatchCount`, `ViewportMatches`.** The count does not locate a match.
  Visible highlighting is zo-ll/trex#99.
- **A search kept open.** trex keeps the search open in copy mode, and calls
  `Run` only when the pane's Gen changed (`internal/app/search.go`). Writes
  stay cheap while it is open. The cost of output moves to the next call
  that brings the search up to date (`Run`, `Feed`, `SelectNext`), which pays
  the feed and `pruneHistory` for all output since the last one.

## Why the trex-side scan was rejected

PR #108 replaced the native search with a scan in trex. The commits stay in
the PR: e52a29f, 4c2f6a9, 7cf4fe4, f718019. In outline:

- It formatted parts of at most 32,768 cells with the plain formatter
  (unwrap), and joined them into one stream with a Rabin–Karp hash.
- It mapped only the match that it took back to a cell, with interpolated
  formats of the part and of the row.
- It ran one part per turn of the main loop. Keys and parts took turns.
  `n`/`N` waited in a queue. A memo kept the matches and the empty spans for
  each Gen.

Measured gains: dense first result 488 ms → 55 µs; common 158–187 ms →
45–60 µs; the longest step 0.2–0.9 ms; a key waited at most 0.15–0.45 ms.

The reviews found these failure classes. Each one needed more knowledge of
the formatter or of the terminal state than the API gives:

1. **e52a29f.**
   - Mapping each candidate walked its line: 5.01 s and 1.57 GB for a dense
     wrapped line at 320 columns.
   - A 1 MiB paste forced a part of 26,000 rows.
   - An old search moved the cursor during a new query or after a resize.
   - Quick `nn` lost a step.
   - Sparse repeats read everything again.
   - Whitespace matches went to other cells than native.
2. **4c2f6a9.**
   - Memo jumps looped forever with long texts.
   - Bytes from before and after an output formed a match that never
     existed.
   - Part edges inside blank cells created `ZY` and lost `Z Y`.
   - Ready keys starved the scan, and the queue dropped repeats.
3. **7cf4fe4.**
   - A part could reach into the screen after the screen check.
   - An erase of the history (CSI 3 J) or a reset (RIS) changes rows that
     were taken as stable, so false matches came back.
   - The shortened blank runs hid matches of all-space texts.
   - A long text with a long blank run fed 2.1 MB in one step.
4. **f718019.**
   - Blank cells that waited for the next part (not yet in the stream)
     crossed a reset, and produced a hit on an `x`.
   - The look-ahead of one part missed `"Z "` backward on stable text, at
     about 1,000 rows of blank cells.
   - The fallback to the native search for texts over 4 KiB took 4.1 s and
     27 MB on a dense wrapped line, and kept 2.6 MiB after copy mode ended.

The root causes:

- **The formatter's stream.** Blank cells are written as spaces only
  before more text of the line. Rows with no text are written as newlines.
  Parts that start inside a line lose that state. A part edge needs state
  that only a read of the rest of the line can give, which is unbounded.
- **Terminal state.** trex has no stamp for the contents of a row. Pane
  `Gen` changes with any output, and rows of the history can change (erase,
  reset, eviction). A Gen check covers bytes in the stream but not the state
  that is still to come. A check of each match in the current text fixes
  part of this, but not the state that was carried.
- **Access.** Cells can be read only one by one over cgo (0.5–0.9 µs each in
  compressed history). Text can be read only as whole formats. So exact
  answers for long lines or long texts cost work that grows with the line
  or the text.
- **The native search** itself has worst cases of over 600 ms in one
  feed, so a fallback to it is not a bound.

Other approaches that were rejected:
- Row overlap between parts instead of a stream: still loses the blank
  cells at a cut.
- Reading the screen in one part: a bound on which rows a step reads, not a
  check of validity.
- A cap on the queue: it drops commands.

## The smallest upstream change

Two problems need upstream changes. Paging alone solves only the second one:

- **The work before any result.** `Run` has no bound, and one `Feed` or
  `Tick`, or the refresh after output (feed and `pruneHistory`), can block
  for hundreds of milliseconds. A bound on the UI needs work that can stop
  after a budget and go on later. That covers the first search, the refresh,
  and pruning.
- **The transfer of the result.** All entries are copied and converted to
  points at once.

The changes, in order of need:

1. **Budgeted, resumable work:** a `Feed`/`Tick` (and the refresh that
   `SelectNext` and `Run` do) that takes a work budget, stops when it is
   used up, and goes on at the next call. This includes an incremental
   `pruneHistory`, O(rows removed) and not O(entries). Without this, no API
   for the result can bound the stall.
2. **Ordered, valid points for one generation, in pages:** for example
   `ghostty_search_matches_points(search, offset, cap, out)`. It would give
   screen points instead of pins, one for each distinct start, in one global
   order, and with a stamp of the terminal state that they belong to. A
   paged wrapper over the current `matchAt(i)` is not enough: its entries
   can repeat a start and break the order (59,904 distinct of 101,648
   entries, and an order break at entry 41,744). With item 1, trex could then
   do a binary search to the copy cursor in O(log n) reads.
3. **Or, instead of 2, a search from a point in a direction,** with the same
   budget: `ghostty_search_next_from(search, point, direction, budget, out)`.
   It returns a screen point, "more work", or "none", with the stamp, so trex
   can drop a stale answer.
4. **Point map fixes:** `appendBlankPoints` gives the spaces of a blank run
   in reverse order, and it stops at the first cell of a page for a run over
   a page edge (trex measured (1,518) for a match at (0,20000)).

None of these changes is made here. The rules for this work exclude
changes to Tide and upstream repositories.

## Next step

Ask upstream for item 1, and for item 2 or 3, with the probe above as
evidence. When they are in a pinned libghostty, change `matches` in
`search.go` to do the search work in budgeted turns of the main loop, and to
read ordered points in pages or ask for the next match from the copy cursor.
Then measure again with `TestSearchProbe`.
