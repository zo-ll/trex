#!/bin/bash
# run_all.sh OLD NEW OUTDIR: run each scenario for both binaries in turn, and
# write one JSON line for each run to OUTDIR/results.jsonl, and the output of
# the bench tool to OUTDIR/bench-{old,new}-N.txt.
set -u
old=$1 new=$2 out=$3
here=$(cd "$(dirname "$0")" && pwd)
mkdir -p "$out"
unset REX_SERVER REX_BLOCK REX_SESSION
res=$out/results.jsonl
run() { # name build binary args...
  local name=$1 build=$2 bin=$3; shift 3
  local r
  r=$(python3 -I "$here/harness.py" "$name" "$bin" "$@" 2>>"$out/errors.txt") || r='{"error": true}'
  printf '{"scenario":"%s","build":"%s","args":"%s","result":%s}\n' "$name" "$build" "$*" "$r" >> "$res"
  echo "$(date +%T) $name $build $* -> $r"
}
both() { # name reps args...
  local name=$1 reps=$2; shift 2
  for i in $(seq "$reps"); do
    run "$name" main "$old" "$@"
    run "$name" branch "$new" "$@"
  done
}

for n in 0 8 32; do both idle 3 "$n" 30; done
for n in 8 32; do both event_load 3 "$n" 30 0.1; done
both event_load 2 32 30 0.02
for n in 0 32; do both start 5 "$n"; done
for n in 0 32; do both picker 5 "$n"; done
run notify_latency branch "$new" 10
both churn 1 300 8
for i in 1 2; do
  "$here/bench" -trex "$old" > "$out/bench-main-$i.txt" 2>&1
  "$here/bench" -trex "$new" > "$out/bench-branch-$i.txt" 2>&1
  echo "$(date +%T) bench $i done"
done
echo "$(date +%T) all done"
