#!/usr/bin/env bash
# Reuse the isolated, quiescent index from replay.sh; each process gets
# its own display, private database copy and private disk cache.
set -euo pipefail
base=$(realpath "${1:?provide replay.sh output directory}")
xvfb=${2:-Xvfb}
work=$(mktemp -d /tmp/auto-photo-idle-XXXXXX)
printf '%s\n' "$work"
run_one() (
 set -e
 cd "$work"
 mkdir -p "$1/library"
 cp "$base/library/library.db" "$1/library/"
 cp -r "$base/library/cache" "$1/library/"
 cp "$base/interactions.json" "$1/"
 ln -s "$base/autophoto" "$1/autophoto"
 "$xvfb" -displayfd 3 -screen 0 1440x1000x24 -nolisten tcp 3>"$1/screen" >"$1/display.log" 2>&1 &
 server=$!
 trap 'kill "$server" 2>/dev/null || true' EXIT
 for _ in {1..100}; do
   if [[ -s "$1/screen" ]]; then break; fi
   sleep .05
 done
 display=$(cat "$1/screen")
 [[ "$display" =~ ^[0-9]+$ ]]
 sed "s/:93/:${display}/g" "$base/measure.py" > "$1/measure.py"
 python3 "$1/measure.py" idle
)
pids=()
for n in {1..10}; do
 run_one "$n" &
 pids+=("$!")
 sleep .3
done
for p in "${pids[@]}"; do wait "$p"; done
python3 - "$work" <<'PY'
import sys, pathlib, statistics, json
p = pathlib.Path(sys.argv[1])
values = [json.loads((p/str(i)/"idle.json").read_text())["values_kib"][0]["VmRSS"]*1024/1e6 for i in range(1,11)]
record = dict(first_sample_after_seconds=60, rss_mb=values, median=statistics.median(values), p95=max(values))
(p/"summary.json").write_text(json.dumps(record,indent=2))
print(record)
PY
