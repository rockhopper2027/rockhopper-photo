#!/bin/sh
# Run in a disposable Debian test container with no network or host home.
set -eu
mkdir -p "$HOME"
(cd /package && sha256sum -c auto-photo-linux-amd64.tar.gz.sha256)
tar xzf /package/auto-photo-linux-amd64.tar.gz -C /tmp
cd /tmp/auto-photo-linux-amd64
./install.sh
if command -v rawtherapee-cli >/dev/null || command -v go >/dev/null; then exit 1; fi
exe="$HOME/.local/share/auto-photo-app/current/auto-photo"
state="$HOME/.local/share/auto-photo"
sha256sum /photos/* > /tmp/before
"$exe" -import /photos >/tmp/app.log 2>&1 &
pid=$!
trap 'kill "$pid" 2>/dev/null || true' EXIT
for i in $(seq 1 80); do
    if ! kill -0 "$pid" 2>/dev/null; then cat /tmp/app.log; exit 1; fi
    if find "$state/cache" -name '*.preview' 2>/dev/null | grep -q preview; then break; fi
    sleep 0.2
done
test -s "$state/library.db"
find "$state/cache" -name '*.preview' | grep -q preview
window=$(xdotool search --onlyvisible --name '^Auto Photo$' | head -1)
test -n "$window"
xdotool windowfocus "$window" mousemove --window "$window" 320 254 click --repeat 2 --delay 100 1
sleep 1
test "$(find "$state/cache" -name '*.preview' | wc -l)" -ge 2
xdotool key f
sleep 0.3
xdotool key Escape key Escape
test ! -e "$state/works"
test ! -e "$state/engine"
if grep -iE 'libwebkit|libjavascriptcore' /proc/"$pid"/maps; then exit 1; fi
kill -TERM "$pid"
wait "$pid" || :
trap - EXIT
cat /tmp/app.log
./uninstall.sh
test ! -f "$exe"
test -s "$state/library.db"
sha256sum -c /tmp/before
echo 'PASS offline native library, thumbnails, viewer, package removal, retained library'
