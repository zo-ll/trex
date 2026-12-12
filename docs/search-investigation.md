# Copy-mode search: investigation (#102)

This note records the investigation of zo-ll/trex#102: the first search in
copy mode, and the first repeat after output, run on the UI loop of trex
and can stop it for a long time. It gives the measurements, the approaches
that were tried and why they were rejected, and the smallest upstream API
that would let trex fix the stall. **trex has no production change from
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
| no match | 1.1–1.4 ms (45 ms total) | 1.3–1.6 ms / 41–167 µs | 0 | 0 | 0 | Feed 0.1–0.4 ms |
| common `e`, 250,000 matches | 8.8 ms | 62 ms / 0.8–1.1 ms | 15–18 ms | 27–30 ms | 14.0 MB | Feed 8.6–9.1 ms, Matches 14–16 ms, points 27–29 ms |
| dense `x`, 1,050,000 matches | 35.5–36.7 ms | 178–225 ms / 4.3–4.4 ms | 64–69 ms | 110–115 ms | 58.8 MB | Feed 35–37 ms, Matches 72–77 ms, points 107–117 ms |
| 4,097 x in one line of 64,000 x, 101,648 matches | 621–628 ms | 332–340 ms / 255–263 ms | 4.3–5.7 ms | 6.5–8.6 ms | 5.7 MB | Feed 311–312 ms |

`SelectNext` and the point of its one match, which avoid the copy of the
whole list: 17–18 ms each (common), 71–72 ms (dense), 314–316 ms (long
text). `SelectNext` updates the search from the terminal on each call.

End to end on c7bf1b6, `find` took 186–187 ms (common) and 449–539 ms
(dense) for the first search, and 55–58 ms and 196–220 ms after one line of
output. A 1 MiB pasted text took about 20 ms. The review measured 4.0 s for
a 4,097-byte text on a line of 250,000 x.

## Native API that was evaluated

- **`Run`, or `Feed` and `Tick`.** The work is bounded per call. But a
  `Feed` after output calls `Screen.pruneHistory`, which is O(matches in the
  history): 9 ms (common) and 36 ms (dense) for one appended line. A text
  much longer than a row makes single feeds of over 600 ms.
- **`Matches`.** It copies all matches, or returns `out_of_space` if the
  buffer is smaller (`c/search.zig`), so it cannot be paged. The matches are
  grid references (pins). Any terminal change can make them invalid, so
  trex must convert each one to a point at once with `PointFromGridRef`.
  That conversion is the largest single cost (27–117 ms).
- **`SelectNext` / `SelectPrevious` / `SelectedMatch`.** They step from the
  selected match, not from the copy cursor, and each call feeds the search
  first (17–316 ms above).
- **`MatchCount`, `ViewportMatches`.** The count does not locate a match.
  Visible highlighting is zo-ll/trex#99.
- **A search kept open across copy mode.** Each output then pays
  `pruneHistory`. On c7bf1b6 the search is open only while copy mode needs
  it.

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
- **The native search** itself has dense worst cases (over 600 ms feeds),
  so a fallback to it is not a bound.

Other approaches that were rejected:
- Row overlap between parts instead of a stream: still loses the blank
  cells at a cut.
- Reading the screen in one part: a bound on which rows a step reads, not a
  check of validity.
- A cap on the queue: it drops commands.

## The smallest upstream change

In order of need. One of the first two is enough for trex to remove the
stall:

1. **Paged matches as screen points:** for example
   `ghostty_search_matches_points(search, offset, cap, out)` over the
   existing `matchAt(i)`, with points instead of pins, and in order from the
   top. This removes the copy and the conversion of all matches. trex can
   then do a binary search to the cursor in O(log n) reads.
2. **A search from a point in a direction,** with a work budget:
   `ghostty_search_next_from(search, point, direction, budget, out)`. It
   returns a screen point, "more work", or "none". With a stamp of the
   contents, trex can drop a stale answer.
3. **An incremental `pruneHistory`,** O(rows removed) and not O(matches),
   so that the `Feed` after output stays bounded.
4. **Point map fixes:** `appendBlankPoints` gives the spaces of a blank run
   in reverse order, and it stops at the first cell of a page for a run over
   a page edge (trex measured (1,518) for a match at (0,20000)).

None of these changes is made here. The rules for this work exclude
changes to Tide and upstream repositories.

## Next step

Ask upstream for item 1 or 2, with the probe above as evidence. When one of
them is in a pinned libghostty, change `matches` in `search.go` to read the
points in pages, or to ask for the next match from the copy cursor, and
measure again with `TestSearchProbe`.
