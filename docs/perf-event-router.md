# Performance: event router (#73, PR #74) against main

This report compares trex at `main` (`58dc580`) with the branch `event-router` at `6111874`. The critic approved `6111874` in review round 5. Both binaries came from clean trees with the same Go version.

## Result

- **Idle, start, keys and output:** no difference outside the noise. trex uses about 14 MiB RSS on both builds, with 0, 8 or 32 other sessions.
- **Server memory:** the Rex server uses up to 2 MiB more with the branch, for the `session.attach_all` watcher.
- **Session picker:** the branch opens the picker in 4.3 ms. `main` needs 18.9 ms for the first open.
- **Notifications from other sessions:** they arrive 2.7 ms (median) after the program writes them.
- **Open issue: CPU under event load from other sessions.** `main` ignores these events. The branch uses about 120 µs of trex CPU for each event, and more for each status change. With 32 sessions that each send 10 events per second, the branch uses 13% of one core, and the server uses 54% more CPU. See [CPU under event load](#cpu-under-event-load).
- **Memory over time:** no leak. With 1000 sessions made and destroyed, the RSS stops at about 1.8 MiB above the start, and the live heap stays at 1 MB.

The issue with the CPU does not block normal use: real agents change their status about once in some seconds, not 10 times in a second. But it scales with the number of sessions. Later commits of this branch take it from 13% to about 5% of one core: see [After the fix](#after-the-fix-b83aa8e) and [Two more corrections in trex](#two-more-corrections-in-trex).

## Method

- Machine: AMD Ryzen AI 9 HX PRO 375 (24 threads), 48 GB RAM, Linux 6.6 under WSL2, Go 1.26.11.
- Each scenario runs one trex under a pseudo-terminal of 120×40 cells, with a Rex server of its own (`rex server run --restore=false`). No other trex client is on that server.
- The harness reads CPU time and RSS from `/proc`, and the live heap from the Go GC trace (`GODEBUG=gctrace=1`, 1 MB steps).
- The two builds run in turn, one scenario at a time. Each table gives the median, and the range in brackets.
- Other programs ran on the machine during the measurements. The ranges show the noise.
- The project's `bench` tool ran twice for each build.

The scripts and the raw results are in [`perf-event-router/`](perf-event-router/). To repeat the run, build `bench` into that folder, then start `run_all.sh OLD_BINARY NEW_BINARY OUTPUT_FOLDER` and `tables.py OUTPUT_FOLDER`.

## Scenarios

- **Idle:** trex shows a session with 2 panes. 0, 8 or 32 other sessions exist, each with 2 windows of 2 panes, all quiet. The measurement takes 30 s.
- **Event load:** after trex starts, 8 or 32 other sessions start a program (`load.sh`). Each period, the program changes its title and its OSC 7501 status (working, then blocked). Each 10 periods, it sends an OSC 9 notification. The period is 0.1 s or 0.02 s. The measurement takes 30 s.
- **Start:** the time from the start of trex to its status line, and the CPU in the first 5 s.
- **Session picker:** the time from `alt+s` to the picker on the screen, two times.
- **Notification latency:** a shell in another session writes the clock time, then an OSC 9. The latency is the time to the OSC 777 of trex.
- **Churn:** trex shows a session. 300 sessions are made and destroyed, with 8 alive at a time. Each one has 2 panes, and its program sets a status and a title.

## Results


### Idle: trex shows one quiet session

| Case | Build | Runs | trex RSS MiB | trex CPU ms in 30 s | server RSS MiB | server CPU ms in 30 s |
| --- | --- | --- | --- | --- | --- | --- |
| 0 other sessions | main | 3 | 14.1 (13.7–14.1) | 20 (20–20) | 54.0 (53.8–54.8) | 110 (110–130) |
| 0 other sessions | branch | 3 | 14.2 (13.7–14.4) | 20 (10–20) | 54.2 (53.8–54.4) | 120 (110–120) |
| 8 other sessions | main | 3 | 14.4 (14.4–14.6) | 20 (20–30) | 57.9 (57.0–58.5) | 140 (130–150) |
| 8 other sessions | branch | 3 | 14.0 (13.9–14.4) | 20 (10–20) | 58.5 (58.1–59.6) | 160 (150–160) |
| 32 other sessions | main | 3 | 14.1 (13.5–14.6) | 20 (10–20) | 67.1 (66.8–69.4) | 180 (170–190) |
| 32 other sessions | branch | 3 | 14.4 (14.2–14.8) | 20 (20–30) | 69.2 (69.2–69.2) | 170 (160–170) |

### Event load in other sessions, for 30 s

| Case | Build | Runs | trex CPU ms | trex peak RSS MiB | trex RSS after MiB | OSC 777 sent | server CPU ms | server RSS MiB |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 8 sessions, 10 changes/s each | main | 3 | 20 (20–20) | 13.9 (13.3–13.9) | 13.9 (13.3–13.9) | 0 (0–0) | 2730 (2660–2740) | 60.0 (59.8–60.0) |
| 8 sessions, 10 changes/s each | branch | 3 | 1030 (1020–1030) | 16.0 (16.0–16.3) | 15.6 (15.0–16.3) | 5 (5–8) | 3440 (3350–3450) | 61.3 (60.8–61.5) |
| 32 sessions, 10 changes/s each | main | 3 | 10 (10–30) | 14.1 (13.3–14.2) | 14.1 (13.3–14.2) | 0 (0–0) | 6680 (6380–6850) | 69.5 (68.9–69.7) |
| 32 sessions, 10 changes/s each | branch | 3 | 3920 (3840–4040) | 16.3 (16.1–16.7) | 16.3 (15.3–16.6) | 10 (10–10) | 10300 (10080–10610) | 69.3 (68.2–69.3) |
| 32 sessions, 50 changes/s each | main | 2 | 20 (10–30) | 13.8 (13.7–13.9) | 13.8 (13.7–13.9) | 0 (0–0) | 19335 (19240–19430) | 70.0 (69.3–70.7) |
| 32 sessions, 50 changes/s each | branch | 2 | 18620 (17620–19620) | 16.9 (16.7–17.2) | 16.3 (16.1–16.5) | 10 (10–10) | 37460 (34260–40660) | 69.8 (69.8–69.8) |

### Start

| Case | Build | Runs | first status line ms | CPU ms in the first 5 s | RSS MiB after 5 s |
| --- | --- | --- | --- | --- | --- |
| 0 other sessions | main | 5 | 6.9 (6.9–12.1) | 20 (10–20) | 13.9 (13.7–14.6) |
| 0 other sessions | branch | 5 | 7.4 (7.0–9.1) | 20 (10–20) | 14.1 (13.7–14.6) |
| 32 other sessions (128 panes) | main | 5 | 7.2 (6.9–9.3) | 20 (10–20) | 13.9 (13.5–14.1) |
| 32 other sessions (128 panes) | branch | 5 | 7.0 (6.8–9.2) | 50 (50–70) | 14.4 (14.1–14.8) |

### Session picker: key to picker

| Case | Build | Runs | first open ms | second open ms |
| --- | --- | --- | --- | --- |
| 0 other sessions | main | 5 | 18.9 (18.8–19.0) | 2.2 (2.2–4.3) |
| 0 other sessions | branch | 5 | 4.2 (2.1–4.3) | 4.3 (2.1–4.4) |
| 32 other sessions (128 panes) | main | 5 | 18.9 (18.9–19.0) | 2.2 (2.1–2.3) |
| 32 other sessions (128 panes) | branch | 5 | 4.3 (4.3–4.4) | 4.2 (2.1–4.5) |

### Churn: sessions that come and go

| Case | Build | Runs | RSS start MiB | RSS middle MiB | RSS end MiB | CPU ms in total |
| --- | --- | --- | --- | --- | --- | --- |
| 300 sessions made and destroyed, 8 alive | main | 1 | 14.1 | 14.1 | 14.1 | 30 |
| 300 sessions made and destroyed, 8 alive | branch | 1 | 13.7 | 14.1 | 14.8 | 720 |

### Notification latency, other session to OSC 777 (branch only)

10 of 10 arrived. Median 2.68 ms, min 2.37 ms, max 5.49 ms.


The notification count under event load is the limit of 5 in 30 s: the branch keeps it, also under load.

### The `bench` tool

The values are the medians of two runs, as `main` → branch.

| Measurement | main | branch |
| --- | --- | --- |
| Key latency p50 / p99, ms | 1.74 / 2.66 | 1.75 / 2.72 |
| Key latency with a busy pane p50 / p99, ms | 1.76 / 3.01 | 1.81 / 3.35 |
| Output, plain / color / wide, MiB/s | 64 / 59 / 62 | 65 / 55 / 59 |
| trex CPU for 10 MiB plain output, ms | 89 | 85 |
| Start, attach to a session, ms | 11.3 | 11.9 |
| Idle PSS with 1 / 10 / 50 windows, MiB | 13.0 / 15.2 / 19.3 | 13.3 / 15.3 / 19.0 |
| Server PSS with 1 / 10 / 50 windows, MiB | 28.0 / 33.1 / 44.0 | 29.3 / 32.8 / 44.8 |

All differences are inside the range between two runs of the same build. The `bench` tool reports memory as PSS (`Pss:` in `/proc/PID/smaps_rollup`), not as RSS, so its memory values are lower than the RSS values of the harness above.

## CPU under event load

A second run split the load into three kinds of event. 32 other sessions each send 10 events per second for 30 s (`load2.sh`).

| Events | trex CPU, main → branch | server CPU, main → branch |
| --- | --- | --- |
| Titles only | 10 → 1180 ms | 6.3 → 6.7 s |
| The same status again ("working") | 30 → 2060 ms | 6.4 → 7.5 s |
| Status changes (working ↔ blocked) | 20 → 3500 ms | 6.5 → 9.4 s |

So two costs add up:

1. **A cost for each event of another session.** 9600 title events cost 1.18 s, about 120 µs each, with almost no extra work on the server. The events have a route (the status of other sessions), so they pass the filter. The cause of 120 µs is not yet known. A probable cause is the work on the main loop after each event, for example a new frame.
2. **Server calls for each status change.** A change to "blocked" goes to `notifyOther`. That function calls `IsSelf`, `session.view`, and `trexShows` (`client.list` and one `client.perform` for each trex) before it applies the limit of 5 notifications in 30 s. So the server does this work also for the notifications that the limit stops.

Proposed corrections (the first one is in `b83aa8e`, see below):

- Apply the limit (`notices.allow`) before the server calls in `notifyOther`.
- Find the cost of each event with a CPU profile, and remove the work that an event without news does not need.
- Measure again with `LOAD_MODE=title`, `working` and `status`.

### After the fix (`b83aa8e`)

Commit `b83aa8e` makes the first correction: `notifyOther` checks the limit before the server calls. Two runs of each build, 32 other sessions × 10 events/s for 30 s:

| Load | trex CPU, `6111874` → `b83aa8e` | server CPU, `6111874` → `b83aa8e` |
| --- | --- | --- |
| Status changes only | 3580, 3400 → 2120, 1910 ms | 9530, 9350 → 7480, 6960 ms |
| Mixed load (`load.sh`) | 4100, 3900 → 2300, 2350 ms | 10470, 10090 → 7940, 7980 ms |

trex still sends 10 notifications in each run.

`b83aa8e` also counted the checks that still ran with the server. A check that ends without a notification, for a pane in sight, then took a place of the limit for some milliseconds, and the limit could refuse a notification that it allows. The next commit counts only the recorded notifications. The saving stays: two more runs of each build gave, for the status changes, trex 3170, 3420 → 2150, 1980 ms and server 8770, 9180 → 7520, 7060 ms; for the mixed load, trex 4130, 4120 → 2460, 2370 ms and server 10540, 10350 → 8260, 7890 ms.

A CPU profile (a build with `runtime/pprof`, not in the branch) shows where the rest of the cost goes:

- With titles only, `rexapi.(*Control).readLoop` takes 72% of the trex CPU: the socket reads and the JSON decode of each event. The filter then drops the event. Each title change is one `block_event:title_changed`, so the server sends no extra events.
- With a repeated status, `readLoop` takes 59%, and the status code of trex (`handleOtherStatus`) takes 4%. Most of the rest is the Go runtime, which gives each event from the read goroutine to the main loop.

`session.attach_all` has only two scopes. `session` leaves out every `block_event`, but trex needs the block events for notifications and program status. So trex must read each event of each session. With the mixed load at 10 events/s from 32 sessions, trex used about 8% of one core after this fix. The next section takes it lower.

### Two more corrections in trex

Rex will not get a finer event scope, so the rest of the cost must go down in trex:

- `2bf6c12` decodes each event once less in the read loop: the envelope and the type of the event come from one decode. Three runs of each build, mixed load: trex 2440, 2400, 2410 → 2240, 2380, 2220 ms.
- The next commit sets `GOMAXPROCS` to 1, unless the environment sets it. Most work of trex runs on one main loop; the other threads of the Go runtime only woke up after each read to look for work. Mixed load: trex 2240, 2260 → 1600, 1440 ms.

The `bench` tool, four runs of each setting (medians, default → `GOMAXPROCS=1`):

| Measurement | default | `GOMAXPROCS=1` |
| --- | --- | --- |
| Key latency p50 / p99, ms | 1.75 / 2.67 | 1.77 / 2.77 |
| With a busy pane p50 / p99, ms | 1.81 / 3.08 | 1.77 / 3.00 |
| Output plain / color / wide, MiB/s | 65 / 57.5 / 63.5 | 65 / 56 / 59 |
| trex CPU for 10 MiB plain output, ms | 90 | 54 |
| Idle PSS with 1 / 10 / 50 windows, MiB | 13.3 / 15.1 / 19.1 | 10.8 / 12.1 / 15.4 |
| Start, ms | 12.3 | 10.6 |

The memory values of `bench` are PSS. The harness measures RSS: idle with one session, three runs of each setting, the median RSS is 12.75 MiB with `GOMAXPROCS=1` and 13.88 MiB with `GOMAXPROCS=24`, so the new default saves about 1.1 MiB of RSS.

The wide output varies from 155 to 173 ms in single runs of both settings. One run with `GOMAXPROCS=1` had a maximum key latency of 4.73 ms with a busy pane; the other three had 3.14 to 3.42 ms, and the default had 3.28 to 3.82 ms.

So with the mixed load from 32 sessions, trex uses about 1.5 s of CPU in 30 s: 5% of one core, against 13% at `6111874`.

## Memory over time

| Sessions made and destroyed | Build | RSS start MiB | RSS middle MiB | RSS end MiB | live heap | CPU |
| --- | --- | --- | --- | --- | --- | --- |
| 1000, 8 alive | main | 13.3 | 13.3 | 13.5 | 1 MB | 80 ms |
| 1000, 8 alive | branch | 13.5 | 15.2 | 15.3 | 1 MB | 2480 ms |

The RSS of the branch grows in the first 500 sessions and then stops. The live heap does not grow. So trex forgets the sessions that end; the higher RSS is memory that the Go runtime keeps. Each new session costs about 2.5 ms of CPU, for the read of that session.

## Limits of this report

- Each scenario ran 1 to 5 times. Small differences, under about 10%, are not significant.
- The split of the event load and the churn of 1000 sessions ran once for each build.
- The heap values have steps of 1 MB, from the GC trace.
- The `main` picker needs about 17 ms more on the first open, also without other sessions. This report does not explain the cause.
- The report does not measure a reconnect after a server restart, or a laptop that sleeps.
- The machine was not idle: other programs ran. The ranges in the tables show the noise.
