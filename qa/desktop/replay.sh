#!/usr/bin/env bash
set -euo pipefail

script_dir="$(cd "$(dirname "$0")" && pwd)"
project="${1:?Pass a project snapshot directory}"
public_raw="${2:?Pass the authorized CC0 ARW sample}"
developed_jpeg="${3:?Pass the authorized developed JPEG}"
xvfb="${4:-Xvfb}"
work="$(mktemp -d /tmp/autophoto-perf-replay-XXXXXX)"
echo "$work"
cp "$script_dir/seed.py" "$script_dir/measure.py" "$work/"
mkdir -p "$work/samples" "$work/photos"
cp --reflink=auto "$public_raw" "$work/samples/public.ARW"
cp --reflink=auto "$developed_jpeg" "$work/samples/developed.jpg"
convert -size 1800x1200 xc:'#d52242' -quality 92 "$work/samples/red.jpg"
convert -size 1200x1800 xc:'#22bf42' -quality 92 "$work/samples/green.jpg"
convert -size 1024x1024 xc:'#2266e8' -quality 92 "$work/samples/blue.jpg"
convert -size 640x360 xc:'#ee9600' -quality 92 "$work/samples/orange.jpg"
sha256sum "$work"/samples/* > "$work/fixtures-before.sha"
(
    cd "$project"
    go build -mod=readonly -trimpath -buildvcs=false -tags sqlite_fts5 -ldflags='-s -w' -o "$work/autophoto" ./cmd/autophoto
)
if DISPLAY=:93 xdpyinfo >/dev/null 2>&1; then
    printf '%s\n' 'X11 :93 already in use' >&2
    exit 1
fi
"$xvfb" :93 -screen 0 1440x1000x24 -nolisten tcp > "$work/xvfb.log" 2>&1 &
xvfb_pid=$!
client_pid=
cleanup() {
    if [[ -n "$client_pid" ]]; then kill "$client_pid" 2>/dev/null || :; fi
    kill "$xvfb_pid" 2>/dev/null || :
}
trap cleanup EXIT
export DISPLAY=:93 GDK_BACKEND=x11 MYGO_GPU=0 GDK_SCALE=1
unset WAYLAND_DISPLAY
export XDG_CONFIG_HOME="$work/config" XDG_CACHE_HOME="$work/xdg-cache" XDG_DATA_HOME="$work/xdg-data"
for _ in {1..50}; do
    if xdpyinfo >/dev/null 2>&1; then break; fi
    sleep 0.1
done
bootstrap() {
    "$work/autophoto" -data "$work/$1" "${@:3}" > "$work/$1.log" 2>&1 &
    client_pid=$!
    python3 - "$work/$1/library.db" "$2" <<'PY'
from pathlib import Path
import sqlite3,sys,time
db=Path(sys.argv[1]); count=int(sys.argv[2])
for _ in range(100):
    try:
        if db.exists():
            con=sqlite3.connect(db)
            seen=con.execute("SELECT count(*) FROM catalog_photos").fetchone()[0]
            con.close()
            if seen==count:break
    except sqlite3.OperationalError:pass
    time.sleep(.05)
else: raise RuntimeError(f"failed to initialize {db}")
PY
    kill "$client_pid"
    wait "$client_pid" || :
    client_pid=
}
bootstrap library 0
bootstrap seed 6 -import "$work/samples"
python3 "$work/seed.py" "$work"
(
  cd "$work"
  python3 - <<'PYTHON'
import measure,time
proc,_=measure.start_app()
try:
    measure.wait_for(lambda:measure.similar(measure.sample([measure.PHOTO_FIRST])[0],measure.RED),timeout=8)
    time.sleep(.8)
finally:
    measure.stop_app(proc)
PYTHON
)
runs="${AUTOPHOTO_PERF_RUNS:-100}"
python3 "$work/measure.py" interactions "$runs"
python3 "$work/measure.py" pagination "$runs"
python3 "$work/measure.py" startup "$runs"
python3 "$work/measure.py" startup-cold "$runs"
if [[ "${AUTOPHOTO_PERF_SKIP_IDLE:-0}" == 0 ]]; then
    python3 "$work/measure.py" idle
fi
sha256sum --check "$work/fixtures-before.sha"
